package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr"
	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/herdrcli"
	"github.com/bon5co/bermuda/v3/internal/store"
)

// Reconcile under herdr-core (S4.5, R1, R5): runs of this backend are resolved
// through their terminal, runs of the other backend are not touched at all.

func rhcBackend(t *testing.T) (*herdr.HC, *herdrtest.Fake) {
	t.Helper()
	hrdIsolate(t)
	fake := herdrtest.NewHC(t).Use("BERMUDA_HC_BIN")
	return herdr.NewHC(), fake
}

func rhcPut(t *testing.T, s *store.Store, r store.Run) store.Run {
	t.Helper()
	if r.Outcome == "" {
		r.Outcome = "running"
	}
	if r.RunDir == "" {
		r.RunDir = filepath.Join(t.TempDir(), "run") // no result.json in it
	}
	if r.StartedAt.IsZero() {
		r.StartedAt = time.Now().Add(-time.Hour)
	}
	if err := s.PutRun(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	return r
}

func rhcGet(t *testing.T, s *store.Store, id string) store.Run {
	t.Helper()
	runs, err := s.Runs(context.Background(), "", 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("run %s not found", id)
	return store.Run{}
}

func rhcTerm(addr, state string, labels map[string]string) string {
	return spcTermJSON(addr, state, "/w", labels)
}

// S4.5: terminal gone -> parked as orphaned, as on the TUI.
func TestReconcileHCRunWhoseTerminalIsGoneIsParkedOrphaned(t *testing.T) {
	s := newStore(t)
	h, fake := rhcBackend(t)
	fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal t5"))
	fake.OnRPC("terminal.list", spcTermsReply())
	rhcPut(t, s, store.Run{ID: "r1", JobID: "j", AgentName: "bm-j-r1", TabID: "hc:t5"})

	n, err := reconcileRuns(context.Background(), s, h)
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	r := rhcGet(t, s, "r1")
	if r.Outcome != "parked" || r.ParkReason != "orphaned" || r.EndedAt == nil {
		t.Errorf("run = %+v", r)
	}
	var target string
	if err := fake.RPC("terminal.get")[0].Param("terminal", &target); err != nil || target != "t5" {
		t.Errorf("asked for %q (%v), want the run's tab t5", target, err)
	}
}

// S4.5: a live terminal means the run is genuinely still going: left alone.
func TestReconcileHCRunWhoseTerminalIsLiveIsLeftRunning(t *testing.T) {
	s := newStore(t)
	h, fake := rhcBackend(t)
	fake.OnRPC("terminal.get", herdrtest.Result(rhcTerm("t5", "live", map[string]string{"bermuda.run": "r1"})))
	rhcPut(t, s, store.Run{ID: "r1", JobID: "j", AgentName: "bm-j-r1", TabID: "hc:t5"})
	n, err := reconcileRuns(context.Background(), s, h)
	if err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if r := rhcGet(t, s, "r1"); r.Outcome != "running" || r.ParkReason != "" || r.EndedAt != nil {
		t.Errorf("run = %+v", r)
	}
}

// R5: a finished terminal ends the run done, never orphaned.
func TestReconcileHCRunWhoseTerminalFinishedEndsDone(t *testing.T) {
	s := newStore(t)
	h, fake := rhcBackend(t)
	fake.OnRPC("terminal.get", herdrtest.Result(rhcTerm("t5", "finished", map[string]string{"bermuda.run": "r1"})))
	rhcPut(t, s, store.Run{ID: "r1", JobID: "j", AgentName: "bm-j-r1", TabID: "hc:t5"})
	rhcPut(t, s, store.Run{ID: "r2", JobID: "j", AgentName: "bm-j-r2", TabID: "hc:t5", Note: "kept note"})

	n, err := reconcileRuns(context.Background(), s, h)
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	r := rhcGet(t, s, "r1")
	if r.Outcome != "done" || r.ParkReason != "" || r.EndedAt == nil || r.Note == "" {
		t.Errorf("run = %+v, want done with a note saying why", r)
	}
	if r2 := rhcGet(t, s, "r2"); r2.Outcome != "done" || r2.Note != "kept note" {
		t.Errorf("a note already on the run must stay: %+v", r2)
	}
}

// R5: the name fallback, via the bermuda.agent label, finds a finished terminal
// whose address the row no longer has.
func TestReconcileHCRunFindsItsFinishedTerminalByAgentLabel(t *testing.T) {
	s := newStore(t)
	h, fake := rhcBackend(t)
	fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal"))
	fake.OnRPC("terminal.list", spcTermsReply(
		rhcTerm("t9", "finished", map[string]string{"bermuda.agent": "bm-j-r1", "bermuda.run": "r1"}),
		rhcTerm("t10", "finished", map[string]string{"bermuda.agent": "bm-legacy", "bermuda.run": "r2"})))
	rhcPut(t, s, store.Run{ID: "r1", JobID: "j", AgentName: "bm-j-r1", TabID: "hc:t5"})
	rhcPut(t, s, store.Run{ID: "r2", JobID: "j", AgentName: "bm-legacy"}) // legacy row: no tab id at all
	if _, err := reconcileRuns(context.Background(), s, h); err != nil {
		t.Fatal(err)
	}
	if r := rhcGet(t, s, "r1"); r.Outcome != "done" {
		t.Errorf("r1 = %+v, want done", r)
	}
	if r := rhcGet(t, s, "r2"); r.Outcome != "done" {
		t.Errorf("r2 (no tab id) = %+v, want done through the label", r)
	}
}

// The terminal of a later run of the same persistent agent says nothing about
// this one.
func TestReconcileHCRunIsNotAdoptedByAnotherRunsTerminal(t *testing.T) {
	s := newStore(t)
	h, fake := rhcBackend(t)
	fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal"))
	fake.OnRPC("terminal.list", spcTermsReply(rhcTerm("t12", "live", map[string]string{"bermuda.agent": "bm-persist", "bermuda.run": "r-later"})))
	rhcPut(t, s, store.Run{ID: "r1", JobID: "j", AgentName: "bm-persist", TabID: "hc:t5"})
	if _, err := reconcileRuns(context.Background(), s, h); err != nil {
		t.Fatal(err)
	}
	if r := rhcGet(t, s, "r1"); r.Outcome != "parked" || r.ParkReason != "orphaned" {
		t.Errorf("run = %+v, want parked orphaned", r)
	}
}

// Not being able to ask is not "gone": the core restarting must not park every
// run on the machine.
func TestReconcileHCLeavesRunsAloneWhenHcCannotBeAsked(t *testing.T) {
	for name, setup := range map[string]func(f *herdrtest.Fake){
		"get fails": func(f *herdrtest.Fake) { f.OnRPC("terminal.get", herdrtest.RPCError("unavailable", "restarting")) },
		"list fails": func(f *herdrtest.Fake) {
			f.OnRPC("terminal.get", herdrtest.RPCError("not_found", "x"))
			f.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "restarting"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			h, fake := rhcBackend(t)
			setup(fake)
			rhcPut(t, s, store.Run{ID: "r1", JobID: "j", AgentName: "bm-j-r1", TabID: "hc:t5"})
			n, err := reconcileRuns(context.Background(), s, h)
			if err != nil || n != 0 {
				t.Fatalf("n=%d err=%v", n, err)
			}
			if r := rhcGet(t, s, "r1"); r.Outcome != "running" || r.ParkReason != "" {
				t.Errorf("run = %+v, want untouched", r)
			}
		})
	}
}

// A result file on disk still decides first, and then hc is not even asked.
func TestReconcileHCAdoptsTheResultFileWithoutAskingHc(t *testing.T) {
	s := newStore(t)
	h, fake := rhcBackend(t)
	ok := writeResult(t, filepath.Join(t.TempDir(), "ok"), `{"status":"ok","note":"merged"}`)
	bad := writeResult(t, filepath.Join(t.TempDir(), "bad"), `{"status":"error","note":"broke"}`)
	rhcPut(t, s, store.Run{ID: "r1", JobID: "j", AgentName: "bm-a", TabID: "hc:t5", RunDir: ok})
	rhcPut(t, s, store.Run{ID: "r2", JobID: "j", AgentName: "bm-b", TabID: "hc:t6", RunDir: bad})
	n, err := reconcileRuns(context.Background(), s, h)
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if r := rhcGet(t, s, "r1"); r.Outcome != "done" || r.Note != "merged" {
		t.Errorf("r1 = %+v", r)
	}
	if r := rhcGet(t, s, "r2"); r.Outcome != "failed" || r.Note != "broke" {
		t.Errorf("r2 = %+v", r)
	}
	if n := len(fake.Calls()); n != 0 {
		t.Errorf("%d hc calls for runs a result file settles", n)
	}
}

// R1: under hc a run of the TUI is not resolved, parked, or adopted from its
// result file; the same for a run whose space is a TUI one.
func TestReconcileHCLeavesTUIRunsExactlyAsTheyAre(t *testing.T) {
	s := newStore(t)
	h, fake := rhcBackend(t)
	done := writeResult(t, filepath.Join(t.TempDir(), "done"), `{"status":"ok","note":"finished under the TUI"}`)
	rhcPut(t, s, store.Run{ID: "tui-result", JobID: "j", AgentName: "bm-a", TabID: "w3:t1", RunDir: done})
	rhcPut(t, s, store.Run{ID: "tui-gone", JobID: "j", AgentName: "bm-b", TabID: "w3:t2"})
	rhcPut(t, s, store.Run{ID: "tui-space", JobID: "j", AgentName: "bm-c", Space: "w7", RunDir: done})
	n, err := reconcileRuns(context.Background(), s, h)
	if err != nil || n != 0 {
		t.Fatalf("n=%d err=%v, want nothing resolved", n, err)
	}
	for _, id := range []string{"tui-result", "tui-gone", "tui-space"} {
		if r := rhcGet(t, s, id); r.Outcome != "running" || r.ParkReason != "" || r.EndedAt != nil || r.Note != "" {
			t.Errorf("%s = %+v, want exactly as stored", id, r)
		}
	}
	if len(fake.Calls()) != 0 {
		t.Errorf("hc was asked about runs that are not its own: %v", fake.Calls())
	}
}

// ...and the other way round.
func TestReconcileTUILeavesHCRunsExactlyAsTheyAre(t *testing.T) {
	s := newStore(t)
	hrdIsolate(t)
	herdrFake := herdrtest.NewHerdr(t)
	t.Setenv("HERDR_BIN_PATH", herdrFake.Bin())
	c := herdrcli.New()
	done := writeResult(t, filepath.Join(t.TempDir(), "done"), `{"status":"ok","note":"finished under hc"}`)
	rhcPut(t, s, store.Run{ID: "hc-result", JobID: "j", AgentName: "bm-a", TabID: "hc:t1", RunDir: done})
	rhcPut(t, s, store.Run{ID: "hc-gone", JobID: "j", AgentName: "bm-b", TabID: "hc:t2"})
	rhcPut(t, s, store.Run{ID: "hc-space", JobID: "j", AgentName: "bm-c", Space: "hc:vs-flow", RunDir: done})
	n, err := reconcileRuns(context.Background(), s, c)
	if err != nil || n != 0 {
		t.Fatalf("n=%d err=%v, want nothing resolved", n, err)
	}
	for _, id := range []string{"hc-result", "hc-gone", "hc-space"} {
		if r := rhcGet(t, s, id); r.Outcome != "running" || r.ParkReason != "" || r.EndedAt != nil || r.Note != "" {
			t.Errorf("%s = %+v, want exactly as stored", id, r)
		}
	}
	if len(herdrFake.Calls()) != 0 {
		t.Errorf("herdr was asked about runs that are not its own: %v", herdrFake.Calls())
	}
}

// With the TUI backend a run of its own is resolved as it always was: an agent
// herdr does not know is parked.
func TestReconcileTUIStillParksItsOwnGoneRuns(t *testing.T) {
	s := newStore(t)
	hrdIsolate(t)
	herdrFake := herdrtest.NewHerdr(t)
	herdrFake.OnCLI("agent get", herdrtest.Fail(1, "agent not found"))
	t.Setenv("HERDR_BIN_PATH", herdrFake.Bin())
	rhcPut(t, s, store.Run{ID: "tui-gone", JobID: "j", AgentName: "bm-b", TabID: "w3:t2"})
	rhcPut(t, s, store.Run{ID: "legacy", JobID: "j", AgentName: "bm-old"}) // no ids at all: nobody's in particular
	n, err := reconcileRuns(context.Background(), s, herdrcli.New())
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	for _, id := range []string{"tui-gone", "legacy"} {
		if r := rhcGet(t, s, id); r.Outcome != "parked" || r.ParkReason != "orphaned" {
			t.Errorf("%s = %+v", id, r)
		}
	}
}

// Both kinds in one store, one pass: only the backend's own is resolved.
func TestReconcileHCResolvesItsOwnAmongMixedRuns(t *testing.T) {
	s := newStore(t)
	h, fake := rhcBackend(t)
	fake.OnRPC("terminal.get", herdrtest.Result(rhcTerm("t5", "finished", nil)))
	rhcPut(t, s, store.Run{ID: "mine", JobID: "j", AgentName: "bm-a", TabID: "hc:t5"})
	rhcPut(t, s, store.Run{ID: "theirs", JobID: "j", AgentName: "bm-b", TabID: "w3:t1"})
	n, err := reconcileRuns(context.Background(), s, h)
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if rhcGet(t, s, "mine").Outcome != "done" || rhcGet(t, s, "theirs").Outcome != "running" {
		t.Error("the wrong run was resolved")
	}
}

// A herdr that nothing answers for cannot judge a run of either kind, and an hc
// run is not the TUI's to touch.
func TestReconcileWithNoBackendLeavesHCRunsAlone(t *testing.T) {
	s := newStore(t)
	done := writeResult(t, filepath.Join(t.TempDir(), "done"), `{"status":"ok"}`)
	rhcPut(t, s, store.Run{ID: "hc-result", JobID: "j", AgentName: "bm-a", TabID: "hc:t1", RunDir: done})
	n, err := reconcileRuns(context.Background(), s, herdr.Down(errors.New("no herdr found")))
	if err != nil || n != 0 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if r := rhcGet(t, s, "hc-result"); r.Outcome != "running" {
		t.Errorf("run = %+v", r)
	}
}

// R1 for parks: a run parked for want of a result is re-read from disk only by
// the backend that owns it.
func TestReconcileParkedRespectsBackendOwnership(t *testing.T) {
	s := newStore(t)
	h, _ := rhcBackend(t)
	done := writeResult(t, filepath.Join(t.TempDir(), "done"), `{"status":"ok","note":"late result"}`)
	rhcPut(t, s, store.Run{ID: "mine", JobID: "j", Outcome: "parked", ParkReason: "orphaned", TabID: "hc:t1", RunDir: done})
	rhcPut(t, s, store.Run{ID: "theirs", JobID: "j", Outcome: "parked", ParkReason: "orphaned", TabID: "w3:t1", RunDir: done})
	rhcPut(t, s, store.Run{ID: "theirs-flow", JobID: "j", Outcome: "parked", ParkReason: "no_result", Space: "w9", RunDir: done})
	rhcPut(t, s, store.Run{ID: "legacy", JobID: "j", Outcome: "parked", ParkReason: "timeout", RunDir: done})

	n, err := reconcileParkedFor(context.Background(), s, h)
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v, want mine and the id-less one", n, err)
	}
	for id, want := range map[string]string{"mine": "done", "legacy": "done", "theirs": "parked", "theirs-flow": "parked"} {
		if r := rhcGet(t, s, id); r.Outcome != want {
			t.Errorf("%s = %+v, want %s", id, r, want)
		}
	}
}

// The periodic pass the daemon runs picks the selected backend itself.
func TestReconcileParkedWithoutABackendFollowsTheSelectedOne(t *testing.T) {
	s := newStore(t)
	hrdIsolate(t)
	t.Setenv("BERMUDA_HERDR", "hc")
	herdrtest.NewHC(t).Use("BERMUDA_HC_BIN")
	done := writeResult(t, filepath.Join(t.TempDir(), "done"), `{"status":"ok"}`)
	rhcPut(t, s, store.Run{ID: "mine", JobID: "j", Outcome: "parked", ParkReason: "orphaned", TabID: "hc:t1", RunDir: done})
	rhcPut(t, s, store.Run{ID: "theirs", JobID: "j", Outcome: "parked", ParkReason: "orphaned", TabID: "w3:t1", RunDir: done})
	n, err := reconcileParked(context.Background(), s)
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if rhcGet(t, s, "mine").Outcome != "done" || rhcGet(t, s, "theirs").Outcome != "parked" {
		t.Error("ownership not applied")
	}
}
