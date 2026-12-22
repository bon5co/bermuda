package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/herdrcli"
	"github.com/bon5co/bermuda/v3/internal/store"
)

func fbEnded(addr, reason string, labels map[string]string) string {
	m := map[string]any{"address": addr, "state": "finished", "cwd": "/w", "labels": labels, "status": nil, "reason": nil}
	if reason != "" {
		m["reason"] = reason
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// R21: a program that ended by itself is done; one something else ended was
// interrupted, and nobody may read that as finished work.
func TestFBReconcileTellsAnExitFromAnInterruption(t *testing.T) {
	for reason, done := range map[string]bool{
		"": true, "exited": true,
		"killed": false, "host_shutdown": false, "holder_lost": false, "stopped_by_restart": false, "server_stop": false,
		"signaled": false, "something_new": false,
	} {
		t.Run("reason="+reason, func(t *testing.T) {
			s := newStore(t)
			h, fake := rhcBackend(t)
			fake.OnRPC("terminal.get", herdrtest.Result(fbEnded("t5", reason, map[string]string{"bermuda.run": "r1"})))
			rhcPut(t, s, store.Run{ID: "r1", JobID: "j", AgentName: "bm-j-r1", TabID: "hc:t5"})
			if n, err := reconcileRuns(context.Background(), s, h); err != nil || n != 1 {
				t.Fatalf("n=%d err=%v", n, err)
			}
			want, park := "done", ""
			if !done {
				want, park = "parked", "orphaned"
			}
			r := rhcGet(t, s, "r1")
			if r.Outcome != want || r.ParkReason != park || r.EndedAt == nil || r.Note == "" {
				t.Errorf("run = %+v, want %s/%s with a note", r, want, park)
			}
		})
	}
}

// ...and the result file still decides first: a killed terminal whose agent had
// written its result is that result.
func TestFBReconcileAKilledTerminalWithAResultIsTheResult(t *testing.T) {
	s := newStore(t)
	h, fake := rhcBackend(t)
	fake.OnRPC("terminal.get", herdrtest.Result(fbEnded("t5", "killed", map[string]string{"bermuda.run": "r1"})))
	dir := writeResult(t, filepath.Join(t.TempDir(), "ok"), `{"status":"ok","note":"merged"}`)
	rhcPut(t, s, store.Run{ID: "r1", JobID: "j", AgentName: "bm-j-r1", TabID: "hc:t5", RunDir: dir})
	if _, err := reconcileRuns(context.Background(), s, h); err != nil {
		t.Fatal(err)
	}
	if r := rhcGet(t, s, "r1"); r.Outcome != "done" || r.Note != "merged" {
		t.Errorf("run = %+v", r)
	}
}

// R22: whose terminal reconcile closes, and whose it must not.
func TestFBReconcileClosesTheTerminalOfARunItSettles(t *testing.T) {
	mine := map[string]string{"bermuda.run": "r1", "bermuda.agent": "bm-j-r1"}
	const ok, failed = `{"status":"ok","note":"merged"}`, `{"status":"error","note":"broke"}`
	for _, tc := range []struct {
		name   string
		job    *store.Job
		run    store.Run
		result string
		term   string
		closed bool
		want   string
	}{
		{name: "live", job: &store.Job{}, result: ok, term: rhcTerm("t5", "live", mine), closed: true, want: "done"},
		{name: "persistent job", job: &store.Job{Persistent: true}, result: ok, term: rhcTerm("t5", "live", mine), want: "done"},
		{name: "persistent agent of a job edited since", job: &store.Job{}, run: store.Run{AgentName: "bmp-j"}, result: ok,
			term: rhcTerm("t5", "live", mine), want: "done"},
		{name: "job no longer on record", result: ok, term: rhcTerm("t5", "live", mine), want: "done"},
		{name: "parked run", job: &store.Job{}, run: store.Run{Outcome: "parked", ParkReason: "agent_lost"}, result: ok,
			term: rhcTerm("t5", "live", mine), want: "done"},
		{name: "failed result", job: &store.Job{}, result: failed, term: rhcTerm("t5", "live", mine), want: "failed"},
		{name: "finished terminal", job: &store.Job{}, result: ok, term: rhcTerm("t5", "finished", mine), want: "done"},
		{name: "another run's terminal", job: &store.Job{}, result: ok,
			term: rhcTerm("t5", "live", map[string]string{"bermuda.run": "r2"}), want: "done"},
		{name: "a terminal bermuda did not start", job: &store.Job{}, result: ok, term: rhcTerm("t5", "live", nil), want: "done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(t)
			h, fake := rhcBackend(t)
			fake.OnRPC("terminal.get", herdrtest.Result(tc.term))
			fake.OnRPC("terminal.list", spcTermsReply())
			fake.OnCLI("read", herdrtest.Out("what the agent said\n"))
			fake.OnCLI("kill", herdrtest.Out("{}"))
			fake.OnCLI("rm", herdrtest.Out("{}"))
			if tc.job != nil {
				tc.job.ID, tc.job.Name, tc.job.Prompt, tc.job.Kind = "j", "j", "do it", "claude"
				if err := s.PutJob(context.Background(), *tc.job); err != nil {
					t.Fatal(err)
				}
			}
			r := tc.run
			r.ID, r.JobID, r.TabID = "r1", "j", "hc:t5"
			if r.AgentName == "" {
				r.AgentName = "bm-j-r1"
			}
			r.RunDir = writeResult(t, filepath.Join(t.TempDir(), "run"), tc.result)
			rhcPut(t, s, r)

			if n, err := reconcileRuns(context.Background(), s, h); err != nil || n != 1 {
				t.Fatalf("n=%d err=%v", n, err)
			}
			if got := rhcGet(t, s, "r1"); got.Outcome != tc.want {
				t.Errorf("run = %+v, want %s", got, tc.want)
			}
			kills, rms := fake.CLI("kill"), fake.CLI("rm")
			if tc.closed {
				if len(kills) != 1 || kills[0].Args[1] != "t5" || len(rms) != 1 || rms[0].Args[1] != "t5" {
					t.Errorf("kill %v rm %v, want t5 ended and removed", kills, rms)
				}
			} else if len(kills)+len(rms) != 0 {
				t.Errorf("kill %v rm %v, want the terminal left alone", kills, rms)
			}
			b, err := os.ReadFile(filepath.Join(r.RunDir, "transcript.txt"))
			if tc.closed != (err == nil) || (tc.closed && string(b) != "what the agent said\n") {
				t.Errorf("transcript %q (%v): it is taken exactly when the screen is about to go", b, err)
			}
		})
	}
}

// Closing is the last thing and the least: what it cannot do changes no outcome, and
// a transcript the runner already took is not written over.
func TestFBReconcileSettlesEveryRunWhateverTheCloseDoes(t *testing.T) {
	s := newStore(t)
	h, fake := rhcBackend(t)
	ctx := context.Background()
	if err := s.PutJob(ctx, store.Job{ID: "j", Name: "j", Prompt: "do it", Kind: "claude"}); err != nil {
		t.Fatal(err)
	}
	fake.OnRPC("terminal.get", herdrtest.Result(rhcTerm("t5", "live", map[string]string{"bermuda.run": "r1"}))).Contains(`"t5"`)
	fake.OnRPC("terminal.get", herdrtest.RPCError("unavailable", "restarting")).Contains(`"t6"`)
	fake.OnCLI("read", herdrtest.Out("a later screen\n"))
	fake.OnCLI("kill", herdrtest.CLIError("unavailable", "busy"))
	dirs := map[string]string{}
	for id, tab := range map[string]string{"r1": "hc:t5", "r2": "hc:t6"} {
		dirs[id] = writeResult(t, filepath.Join(t.TempDir(), id), `{"status":"ok","note":"merged"}`)
		rhcPut(t, s, store.Run{ID: id, JobID: "j", AgentName: "bm-j-" + id, TabID: tab, RunDir: dirs[id]})
	}
	if err := os.WriteFile(filepath.Join(dirs["r1"], "transcript.txt"), []byte("the runner's copy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, err := reconcileRuns(ctx, s, h); err != nil || n != 2 {
		t.Fatalf("n=%d err=%v, want both settled", n, err)
	}
	for id := range dirs {
		if r := rhcGet(t, s, id); r.Outcome != "done" {
			t.Errorf("%s = %+v", id, r)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dirs["r1"], "transcript.txt")); string(b) != "the runner's copy\n" {
		t.Errorf("transcript is now %q", b)
	}
}

// The TUI's tabs are not reconcile's to close: it never did.
func TestFBReconcileOnTheTUIClosesNothing(t *testing.T) {
	s := newStore(t)
	hrdIsolate(t)
	fake := herdrtest.NewHerdr(t).Use("HERDR_BIN_PATH")
	if err := s.PutJob(context.Background(), store.Job{ID: "j", Name: "j", Prompt: "do it", Kind: "claude"}); err != nil {
		t.Fatal(err)
	}
	dir := writeResult(t, filepath.Join(t.TempDir(), "ok"), `{"status":"ok"}`)
	rhcPut(t, s, store.Run{ID: "r1", JobID: "j", AgentName: "bm-j-r1", TabID: "w3:t1", RunDir: dir})
	if n, err := reconcileRuns(context.Background(), s, herdrcli.New()); err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if n := len(fake.Calls()); n != 0 {
		t.Errorf("herdr was asked %d things", n)
	}
}
