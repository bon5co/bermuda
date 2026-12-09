package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// idleHerdr is a stand-in herdr binary for promptAndClassify. Every prompt
// settles at once, and "agent get" reports whatever status the test last put
// in its status file, so a test can move the agent between idle, working,
// blocked and done while the runner is watching it.
type idleHerdr struct {
	t          *testing.T
	bin        string
	statusFile string
}

func newIdleHerdr(t *testing.T, status herdrcli.AgentStatus) *idleHerdr {
	t.Helper()
	dir := t.TempDir()
	h := &idleHerdr{t: t, bin: filepath.Join(dir, "herdr"), statusFile: filepath.Join(dir, "status")}
	h.set(status)
	script := "#!/bin/sh\n" +
		"case \"$1 $2\" in\n" +
		"'agent get') printf '{\"result\":{\"agent\":{\"name\":\"%s\",\"agent_status\":\"%s\"}}}' \"$3\" \"$(cat " + h.statusFile + ")\" ;;\n" +
		"'agent read') printf 'transcript' ;;\n" +
		"*) printf '{\"result\":{}}' ;;\n" +
		"esac\n"
	if err := os.WriteFile(h.bin, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake herdr: %v", err)
	}
	return h
}

// set is called from the tests' own goroutines, where t.Fatal is not allowed;
// a failed write shows up as the outcome assertion failing instead.
func (h *idleHerdr) set(status herdrcli.AgentStatus) {
	_ = os.WriteFile(h.statusFile, []byte(status), 0o644)
}

func (h *idleHerdr) runner() *Runner {
	return &Runner{Herdr: &herdrcli.Client{Bin: h.bin}, ResultPoll: 5 * time.Millisecond}
}

func idleRun(t *testing.T) *Run {
	return &Run{RunDir: t.TempDir(), AgentName: "bm-idle", TabID: "t1", PaneID: "p1", Outcome: OutcomeParked, ParkReason: ParkNoResult}
}

// The incident: a self-improvement build agent ended its turn waiting on a
// background Monitor. herdr reported it idle with no result.json yet, bermuda
// parked the step no_result on the spot, and overwatch retried it into the same
// worktree — while the first agent was still alive, went on to merge
// its pull request, removed the worktree and wrote its result six minutes
// later. Idle without a result is a turn that ended, not a run that ended.
func TestIdleAgentWithoutResultIsWatchedUntilItWrites(t *testing.T) {
	h := newIdleHerdr(t, herdrcli.StatusIdle)
	r := h.runner()
	run := idleRun(t)

	go func() {
		time.Sleep(60 * time.Millisecond)
		h.set(herdrcli.StatusWorking) // the background task fired; the agent re-works
		time.Sleep(60 * time.Millisecond)
		_ = writeResult(run.RunDir, Result{Status: "ok", Note: "merged acme/widget#123"})
		h.set(herdrcli.StatusIdle)
	}()

	start := time.Now()
	got, err := r.promptAndClassify(context.Background(), run, Job{ID: "build", Timeout: 10 * time.Second}, run.RunDir)
	if err != nil {
		t.Fatalf("promptAndClassify: %v", err)
	}
	if got.Outcome != OutcomeDone || got.ParkReason != "" {
		t.Fatalf("outcome %q/%q, want done with no park", got.Outcome, got.ParkReason)
	}
	if got.Result == nil || got.Result.Note != "merged acme/widget#123" {
		t.Errorf("result not adopted: %+v", got.Result)
	}
	if _, err := os.Stat(filepath.Join(run.RunDir, ErrFile)); err == nil {
		t.Error("a run that finished must not leave a park note for overwatch")
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("took %s: the result should end the wait as soon as it lands", elapsed)
	}
}

// The watch is bounded by the job's own budget: an agent that really did stop
// without writing a result still parks no_result, just not before its time.
func TestIdleAgentThatNeverWritesParksAtTheDeadline(t *testing.T) {
	h := newIdleHerdr(t, herdrcli.StatusIdle)
	r := h.runner()
	run := idleRun(t)

	start := time.Now()
	got, _ := r.promptAndClassify(context.Background(), run, Job{ID: "build", Timeout: 150 * time.Millisecond}, run.RunDir)
	elapsed := time.Since(start)
	if got.Outcome != OutcomeParked || got.ParkReason != ParkNoResult {
		t.Fatalf("outcome %q/%q, want parked/no_result", got.Outcome, got.ParkReason)
	}
	if elapsed < 100*time.Millisecond {
		t.Errorf("parked after %s: an idle agent must be watched until the deadline", elapsed)
	}
	if elapsed > 5*time.Second {
		t.Errorf("waited %s past a 150ms budget", elapsed)
	}
}

// An agent whose session exited cannot write anything more, so there is
// nothing to watch for and the park is immediate.
func TestIdleAgentThatExitsStopsTheWatch(t *testing.T) {
	h := newIdleHerdr(t, herdrcli.StatusIdle)
	r := h.runner()
	run := idleRun(t)

	go func() {
		time.Sleep(30 * time.Millisecond)
		h.set(herdrcli.StatusDone)
	}()

	start := time.Now()
	got, _ := r.promptAndClassify(context.Background(), run, Job{ID: "build", Timeout: time.Minute}, run.RunDir)
	if got.Outcome != OutcomeParked || got.ParkReason != ParkNoResult {
		t.Fatalf("outcome %q/%q, want parked/no_result", got.Outcome, got.ParkReason)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("watched an exited agent for %s", elapsed)
	}
}

// An agent that went back to work and then stopped on a permission prompt is
// waiting on a human, and says so rather than reading as resultless.
func TestIdleAgentThatBlocksParksBlocked(t *testing.T) {
	h := newIdleHerdr(t, herdrcli.StatusIdle)
	r := h.runner()
	run := idleRun(t)

	go func() {
		time.Sleep(30 * time.Millisecond)
		h.set(herdrcli.StatusBlocked)
	}()

	start := time.Now()
	got, _ := r.promptAndClassify(context.Background(), run, Job{ID: "build", Timeout: time.Minute}, run.RunDir)
	if got.Outcome != OutcomeParked || got.ParkReason != ParkBlocked {
		t.Fatalf("outcome %q/%q, want parked/blocked", got.Outcome, got.ParkReason)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("watched a blocked agent for %s", elapsed)
	}
}
