package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/flow"
	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// R35 on the runner: what the review test rv23 leaves open.

const feRunID = "20261222T160000Z-ship-ask"

// feRig is a runner whose step ran before and left the terminal t4 behind; "" for its
// status is none. The step's own launch starts t5, as in newHCRig.
func feRig(t *testing.T, status string) (*hcRig, Job) {
	t.Helper()
	t.Setenv("HC_TERMINAL_ID", "")
	rig := newHCRig(t, feRunID)
	rig.writeResult("ok")
	job := hcJob()
	job.ID, job.feAgain = "ship-ask", true
	left := runnerTerm("t4", "live", 0, status, map[string]string{"bermuda.run": feRunID, "bermuda.agent": agentName(job.ID, feRunID)})
	rig.fake.OnRPC("terminal.list", herdrtest.Result(runnerList(left))).Contains(`"bermuda.run"`)
	rig.fake.OnRPC("terminal.get", herdrtest.Result(left)).Contains(`"t4"`)
	return rig, job
}

func (r *hcRig) feChanges() string {
	r.t.Helper()
	var out []string
	for _, c := range r.fake.CLI("") {
		if a := c.Args; a[0] == "kill" || a[0] == "rm" {
			out = append(out, c.Line())
		} else if a[0] == "run" {
			out = append(out, "run")
		}
	}
	return strings.Join(out, ", ")
}

func TestFEAResumedStepEndsItsEarlierTerminalAndStartsAfresh(t *testing.T) {
	for _, status := range []string{"", "idle", "done", "blocked", "error"} {
		t.Run("status "+status, func(t *testing.T) {
			rig, job := feRig(t, status)
			run, err := rig.runner.Execute(context.Background(), job, feRunID)
			if err != nil || run.Outcome != OutcomeDone || run.TabID != "hc:t5" {
				t.Errorf("outcome %q/%q in %q, err %v", run.Outcome, run.ParkReason, run.TabID, err)
			}
			if got := rig.feChanges(); got != "kill t4, rm t4, run, kill t5, rm t5" {
				t.Errorf("ran %q, want t4 gone before the launch", got)
			}
		})
	}
}

func TestFEAResumedStepLeavesATerminalInUseAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		status, self string
		inside       bool
	}{
		"its agent is working":            {"working", "", false},
		"the resume was typed in it":      {"idle", "t4", true},
		"or in a terminal it was given":   {"idle", "t9", true},
		"working, and it was typed there": {"working", "t4", false},
	} {
		t.Run(name, func(t *testing.T) {
			rig, job := feRig(t, tc.status)
			t.Setenv("HC_TERMINAL_ID", tc.self)
			rig.fake.OnRPC("terminal.list", herdrtest.Result(runnerList(
				runnerTerm("t4", "live", 0, tc.status, nil),
				`{"address":"t9","state":"live","parent":"t4","labels":{},"status":null}`))).Contains(`"all":true`)
			run, err := rig.runner.Execute(context.Background(), job, feRunID)
			var held *FeHeld
			if !errors.As(err, &held) || held.ID != "hc:t4" || held.Inside != tc.inside || !strings.Contains(err.Error(), "t4") {
				t.Errorf("err = %v, want it to name t4 (inside: %v)", err, tc.inside)
			}
			if got := rig.feChanges(); got != "" || run.Outcome != OutcomeParked {
				t.Errorf("ran %q, outcome %q, want nothing ended and nothing launched", got, run.Outcome)
			}
		})
	}
}

// Not knowing what is there is not "nothing is there" (R32).
func TestFEAResumedStepFailsWhenNobodyCanSayWhatItLeft(t *testing.T) {
	old := fcLookFor
	fcLookFor = 300 * time.Millisecond
	t.Cleanup(func() { fcLookFor = old })
	rig, job := feRig(t, "idle")
	rig.fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "core is restarting")).Contains(`"bermuda.run"`)
	_, err := rig.runner.Execute(context.Background(), job, feRunID)
	if err == nil || !strings.Contains(err.Error(), "core is restarting") || rig.feChanges() != "" {
		t.Errorf("err %v, ran %q", err, rig.feChanges())
	}
}

// Only a step that ran before asks, and only for its own: a taken name anywhere else
// stays an error.
func TestFEATakenNameThatIsNotTheStepsStaysAnError(t *testing.T) {
	for name, again := range map[string]bool{"a first launch": false, "a resume that meets another run's": true} {
		t.Run(name, func(t *testing.T) {
			rig, job := feRig(t, "idle")
			job.feAgain = again
			if again {
				rig.fake.OnRPC("terminal.list", herdrtest.Result(runnerList(runnerTerm("t4", "live", 0, "idle",
					map[string]string{"bermuda.run": "another", "bermuda.agent": agentName(job.ID, feRunID)})))).Contains(`"bermuda.run"`)
			}
			rig.fake.OnCLI("run", herdrtest.CLIError("name_taken", "a live terminal is already named x"))
			_, err := rig.runner.Execute(context.Background(), job, feRunID)
			if err == nil || !strings.Contains(err.Error(), "name_taken") || rig.feChanges() != "run" {
				t.Errorf("err %v, ran %q", err, rig.feChanges())
			}
		})
	}
}

// A flow knows which of its launches are not the first: a resumed step, a step a
// backward edge returned to, and an overwatch whose supervisor was killed.
func TestFEAFlowMarksWhatRanBefore(t *testing.T) {
	dir := t.TempDir()
	var marked []string
	w := &Flow{Launch: func(_ context.Context, job Job, runID, _ string) (*Run, error) {
		m := strings.TrimPrefix(runID, "r1-")
		if job.feAgain {
			m += " again"
		}
		marked = append(marked, m)
		return &Run{Outcome: OutcomeParked, ParkReason: ParkBlocked}, nil
	}}
	def := flow.Flow{ID: "ship", Steps: []store.Step{{ID: "ask", Agent: "do it"}}}
	job := store.Job{ID: "ship", CWD: "/work", Kind: "claude", Model: "sonnet"}
	resume := func() { _, _ = w.Execute(context.Background(), job, def, "", "r1", dir) }
	resume()
	if err := os.Remove(overwatchLedgerPath(dir)); err != nil { // killed before it was written
		t.Fatal(err)
	}
	resume()
	ow := flow.OverwatchStepID
	if got, want := strings.Join(marked, ", "), "ask, "+ow+", ask again, "+ow+" again"; got != want {
		t.Errorf("launched %q, want %q", got, want)
	}
}

// A refusal is the end of the resume, not a failure for the overwatch to judge.
func TestFEAHeldTerminalIsNotPutToTheOverwatch(t *testing.T) {
	launches := 0
	w := &Flow{Launch: func(context.Context, Job, string, string) (*Run, error) {
		launches++
		run := &Run{Outcome: OutcomeParked, ParkReason: ParkNoResult}
		return run, run.fail(&FeHeld{ID: "hc:t4", Agent: "bm-ask"})
	}}
	def := flow.Flow{ID: "ship", Steps: []store.Step{{ID: "ask", Agent: "do it"}}}
	wr, err := w.Execute(context.Background(), store.Job{ID: "ship", Model: "sonnet"}, def, "", "r1", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "hc:t4") || wr.Outcome != OutcomeParked || launches != 1 {
		t.Errorf("%d launches, outcome %q, err %v, want one and the refusal", launches, wr.Outcome, err)
	}
}

// What FeResumable asks about: agent steps that were started and are not done.
func TestFEResumableAsksOnlyAboutStepsStillToBeDone(t *testing.T) {
	rig, _ := feRig(t, "working")
	dir := t.TempDir()
	def := flow.Flow{ID: "ship", Steps: []store.Step{{ID: "test", Run: "true"}, {ID: "plan", Agent: "x"}, {ID: "ask", Agent: "x"}}}
	job := store.Job{ID: "ship", Model: "sonnet"}
	check := func() error {
		return rig.runner.FeResumable(context.Background(), job, def, strings.TrimSuffix(feRunID, "-ask"), dir)
	}
	if err := check(); err != nil || len(rig.fake.RPC("")) != 0 {
		t.Errorf("a run that is only starting: err %v after %d questions, want none", err, len(rig.fake.RPC("")))
	}
	for _, id := range []string{"test", "plan"} {
		if err := os.MkdirAll(StepDir(dir, id), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(StepDir(dir, "plan"), "result.json"), []byte(`{"status":"ok","note":"n"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := check(); err != nil || len(rig.fake.RPC("")) != 0 {
		t.Errorf("only a command step and a finished one: err %v after %d questions, want none", err, len(rig.fake.RPC("")))
	}
	if err := os.MkdirAll(StepDir(dir, "ask"), 0o755); err != nil {
		t.Fatal(err)
	}
	var held *FeHeld
	if err := check(); !errors.As(err, &held) || held.ID != "hc:t4" || !strings.Contains(err.Error(), "step ask") {
		t.Errorf("err = %v, want step ask held by hc:t4", err)
	}
	if got := rig.feChanges(); got != "" {
		t.Errorf("ran %q", got)
	}
}
