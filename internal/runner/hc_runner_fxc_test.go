package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// Fix round 2 C on the runner: what the review tests rv16b and rv20 leave open.

// ------------------------------------------------------------------- R24, start

// fcSends is what was typed into the agent, in order.
func (r *hcRig) fcSends() []string {
	r.t.Helper()
	var out []string
	for _, c := range r.fake.CLI("send") {
		out = append(out, strings.TrimPrefix(c.Line(), "send t5 -- "))
	}
	return out
}

// fcAssertParkedSilent checks the whole of R24's park: nothing typed, blocked at the
// start timeout and not at the job's, the terminal left for a person, and the note
// where each of its readers looks.
func fcAssertParkedSilent(t *testing.T, rig *hcRig, run *Run, err error, took time.Duration) {
	t.Helper()
	if err != nil {
		t.Errorf("Execute: %v", err)
	}
	if sends := rig.fcSends(); len(sends) != 0 {
		t.Errorf("typed %q into an agent that never reported a status", sends)
	}
	if run.Outcome != OutcomeParked || run.ParkReason != ParkBlocked || run.Status != herdrcli.StatusBlocked {
		t.Errorf("outcome %q/%q status %q, want parked/blocked", run.Outcome, run.ParkReason, run.Status)
	}
	if took < rig.runner.StartTimeout || took > 15*time.Second {
		t.Errorf("parked after %s, want the start timeout of %s", took, rig.runner.StartTimeout)
	}
	if n := len(rig.fake.CLI("kill")) + len(rig.fake.CLI("rm")); n != 0 {
		t.Error("the terminal was closed: a person has to answer the dialog in it")
	}
	b, _ := os.ReadFile(filepath.Join(rig.runDir, ErrFile))
	for where, note := range map[string]string{"the row's note": run.Note(), ErrFile: string(b)} {
		if !strings.Contains(note, "never reported a status") || !strings.Contains(note, "start-up dialog") {
			t.Errorf("%s = %q, want it to say that the agent never reported a status", where, note)
		}
	}
}

func TestFCSilentFreshAgentParksBlockedWithTheReason(t *testing.T) {
	const runID = "20261222T140000Z-nightly"
	rig := newHCRig(t, runID)
	rig.runner.StartTimeout = time.Second
	rig.faAgentIs(runnerTerm("t5", "live", 0, "", map[string]string{"bermuda.run": runID}))()
	job := hcJob()
	job.Timeout = time.Minute

	start := time.Now()
	run, err := rig.runner.Execute(context.Background(), job, runID)
	fcAssertParkedSilent(t, rig, run, err, time.Since(start))
	if got := strings.Join(rig.labelPhases(), "|"); got != "parked: blocked|running" {
		t.Errorf("state labels = %q, want running and then parked: blocked", got)
	}
	if run.TabID != "hc:t5" {
		t.Errorf("the run names tab %q, want the terminal the person has to go to", run.TabID)
	}
}

// The rule is about the first prompt of a run, not about launches: the next run of a
// persistent job finds the agent still at its dialog, and /clear would answer it as
// surely as the job prompt would.
func TestFCSilentReusedAgentIsNotTypedIntoEither(t *testing.T) {
	for name, keep := range map[string]bool{"cleared first": false, "keeps its context": true} {
		t.Run(name, func(t *testing.T) {
			const runID = "20261222T140100Z-nightly"
			rig := newHCRig(t, runID)
			rig.runner.StartTimeout = time.Second
			agent := persistentAgentName("nightly")
			rig.faAgentIs(runnerTerm("t5", "live", 0, "", map[string]string{"bermuda.run": "earlier", "bermuda.agent": agent}))()
			job := hcJob()
			job.Persistent, job.KeepContext, job.Timeout = true, keep, time.Minute

			start := time.Now()
			run, err := rig.runner.Execute(context.Background(), job, runID)
			fcAssertParkedSilent(t, rig, run, err, time.Since(start))
			if n := len(rig.fake.CLI("run")); n != 0 {
				t.Errorf("%d launches beside an agent that is there", n)
			}
		})
	}
}

// A status that is only late is waited for, and then the run goes on as ever.
func TestFCReusedAgentWithALateStatusIsClearedAndPrompted(t *testing.T) {
	const runID = "20261222T140200Z-nightly"
	rig := newHCRig(t, runID)
	rig.writeResult("ok")
	labels := map[string]string{"bermuda.run": "earlier", "bermuda.agent": persistentAgentName("nightly")}
	silent := herdrtest.Result(runnerTerm("t5", "live", 3, "", labels))
	idle := func(turn int) herdrtest.Reply {
		return herdrtest.Result(runnerTerm("t5", "live", turn, "idle", labels))
	}
	rig.fake.OnRPC("terminal.list", // by name: the lookup, the wait's first look, the prompt after /clear
		herdrtest.Result(runnerList(runnerTerm("t5", "live", 3, "", labels))),
		herdrtest.Result(runnerList(runnerTerm("t5", "live", 3, "", labels))),
		herdrtest.Result(runnerList(runnerTerm("t5", "live", 4, "idle", labels)))).Contains("bermuda.agent")
	rig.fake.OnRPC("terminal.get", silent, silent, idle(3), idle(4), idle(5))
	rig.fake.OnCLI("wait", herdrtest.Out("{}"))
	job := hcJob()
	job.Persistent = true

	run, err := rig.runner.Execute(context.Background(), job, runID)
	if err != nil || run.Outcome != OutcomeDone {
		t.Errorf("Execute: %v, outcome %q/%q", err, run.Outcome, run.ParkReason)
	}
	if sends := rig.fcSends(); len(sends) != 2 || sends[0] != "/clear" || !strings.HasPrefix(sends[1], "Read the file ") {
		t.Errorf("typed %q, want /clear and then the job prompt", sends)
	}
}

// Only the first thing a run types waits. /clear ends one session of the agent and
// starts another, and a status that is missing for that moment is not a dialog.
func TestFCPromptAfterAClearDoesNotWaitForAStatus(t *testing.T) {
	const runID = "20261222T140300Z-nightly"
	rig := newHCRig(t, runID)
	rig.runner.StartTimeout = time.Second
	rig.writeResult("ok")
	labels := map[string]string{"bermuda.run": "earlier", "bermuda.agent": persistentAgentName("nightly")}
	idle := herdrtest.Result(runnerList(runnerTerm("t5", "live", 3, "idle", labels)))
	silent := runnerTerm("t5", "live", 4, "", labels) // from the end of /clear until it is prompted
	rig.fake.OnRPC("terminal.list", idle, idle, herdrtest.Result(runnerList(silent))).Contains("bermuda.agent")
	rig.fake.OnRPC("terminal.get", herdrtest.Result(runnerTerm("t5", "live", 4, "idle", labels)), herdrtest.Result(silent))
	rig.fake.OnCLI("wait", herdrtest.Out("{}"))
	ended := rig.faAgentIs(runnerTerm("t5", "live", 5, "idle", labels))
	over, joined := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(joined)
		for len(rig.fake.CLI("send")) < 2 {
			select {
			case <-over:
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
		ended()
	}()
	job := hcJob()
	job.Persistent, job.Timeout = true, 30*time.Second

	run, err := rig.runner.Execute(context.Background(), job, runID)
	close(over)
	<-joined
	if err != nil || run.Outcome != OutcomeDone {
		t.Errorf("Execute: %v, outcome %q/%q", err, run.Outcome, run.ParkReason)
	}
	if sends := rig.fcSends(); len(sends) != 2 {
		t.Errorf("typed %q, want /clear and the job prompt", sends)
	}
}

// R19 at the start: an agent that ends on its way up ends the run, typed into or not.
func TestFCAgentThatEndsBeforeItsFirstStatusEndsTheRun(t *testing.T) {
	const runID = "20261222T140400Z-nightly"
	rig := newHCRig(t, runID)
	rig.runner.StartTimeout = time.Minute
	labels := map[string]string{"bermuda.run": runID}
	rig.faAgentIs(runnerTerm("t5", "live", 0, "", labels))()
	time.AfterFunc(time.Second, rig.faAgentIs(runnerTerm("t5", "finished", 0, "", labels)))

	start := time.Now()
	run, err := rig.runner.Execute(context.Background(), hcJob(), runID)
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("held for %s after the agent had ended", took)
	}
	if err != nil || run.Outcome != OutcomeParked || run.ParkReason != ParkNoResult || run.Status != herdrcli.StatusDone {
		t.Errorf("Execute: %v, outcome %q/%q status %q, want parked/no_result done", err, run.Outcome, run.ParkReason, run.Status)
	}
	if sends := rig.fcSends(); len(sends) != 0 {
		t.Errorf("typed %q into a terminal that had ended", sends)
	}
}

// When hc never answers during the wait, nothing is known of the agent and nothing
// was typed: that is losing sight of it, at once and with hc's reason, not a dialog
// and not a job budget spent on a result nobody was asked for.
func TestFCStartThatCannotBeWatchedIsAgentLost(t *testing.T) {
	const runID = "20261222T140500Z-nightly"
	rig := newHCRig(t, runID)
	rig.runner.StartTimeout = time.Second
	down := herdrtest.RPCError("unavailable", "core is restarting")
	rig.fake.OnRPC("terminal.list", down).Contains("bermuda.agent")
	rig.fake.OnRPC("terminal.get", down)
	job := hcJob()
	job.Timeout = time.Minute

	start := time.Now()
	run, err := rig.runner.Execute(context.Background(), job, runID)
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("held for %s", took)
	}
	if err == nil || !strings.Contains(err.Error(), "core is restarting") || run.ParkReason != ParkAgentLost {
		t.Errorf("Execute: %v, park reason %q, want agent_lost with hc's reason", err, run.ParkReason)
	}
	if sends := rig.fcSends(); len(sends) != 0 {
		t.Errorf("typed %q", sends)
	}
}

// Getting the agent up is not the job's time. The agent here takes longer to report
// than its job's whole timeout, ends its turn at once and writes its result a second
// later, which is inside the budget counted from the prompt and outside it counted
// from the launch.
func TestFCStartUpDoesNotUseUpTheJobsTimeout(t *testing.T) {
	const runID = "20261222T140600Z-nightly"
	rig := newHCRig(t, runID)
	labels := map[string]string{"bermuda.run": runID}
	rig.faAgentIs(runnerTerm("t5", "live", 0, "", labels))()
	ready := rig.faAgentIs(runnerTerm("t5", "live", 0, "idle", labels))
	ended := rig.faAgentIs(runnerTerm("t5", "live", 1, "done", labels))
	rig.fake.OnCLI("send", herdrtest.Out(`{"started":true,"status":"idle","turn":0}`))
	rig.fake.OnCLI("wait", herdrtest.Out("{}"))
	time.AfterFunc(3500*time.Millisecond, ready)
	wait := rig.faAfterFirstSend(faStep{0, ended}, faStep{time.Second, func() {
		tmp := filepath.Join(rig.runDir, "tmp")
		if err := os.MkdirAll(tmp, 0o755); err != nil {
			t.Error(err)
		}
		if err := writeResult(tmp, Result{Status: "ok"}); err != nil {
			t.Error(err)
		}
		if err := os.Rename(filepath.Join(tmp, "result.json"), filepath.Join(rig.runDir, "result.json")); err != nil {
			t.Error(err)
		}
	}})
	job := hcJob()
	job.Timeout = 3 * time.Second

	run, err := rig.runner.Execute(context.Background(), job, runID)
	wait()
	if err != nil || run.Outcome != OutcomeDone {
		t.Errorf("Execute: %v, outcome %q/%q, want done", err, run.Outcome, run.ParkReason)
	}
}

// --------------------------------------------------- R32, a look that has failed

// fcFastLooks shrinks the time a failed look is made again for.
func fcFastLooks(t *testing.T) {
	t.Helper()
	oldFor, oldEvery := fcLookFor, fcLookEvery
	fcLookFor, fcLookEvery = 200*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { fcLookFor, fcLookEvery = oldFor, oldEvery })
}

const fcFlowSpace = "hc:vs-flows-heals-abc123"

// No answer about the space fails the step with the reason. It is not launched
// anywhere, and no other space is opened for it.
func TestFCStepWhoseSpaceCannotBeLookedUpFails(t *testing.T) {
	for name, space := range map[string]string{"a flow's space": fcFlowSpace, "a space of herdr-app's": "hc:s-1"} {
		t.Run(name, func(t *testing.T) {
			fcFastLooks(t)
			const runID = "20261222T140700Z-heals-verify"
			rig := newHCRig(t, runID)
			rig.fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "core is restarting"))
			job := hcJob()
			job.WorkspaceID = space

			run, err := rig.runner.Execute(context.Background(), job, runID)
			if err == nil || !strings.Contains(err.Error(), "core is restarting") || !strings.Contains(err.Error(), space) {
				t.Errorf("err = %v, want hc's reason and the space", err)
			}
			if run.Outcome != OutcomeParked || !strings.Contains(run.Note(), "core is restarting") {
				t.Errorf("outcome %q, note %q", run.Outcome, run.Note())
			}
			if n := len(rig.fake.CLI("run")); n != 0 {
				t.Errorf("the step was launched %d times without its space", n)
			}
			if n := len(rig.fake.RPC("doc.set")); n != 0 {
				t.Errorf("the record of spaces was written %d times", n)
			}
			if n := len(rig.fake.RPC("doc.get")); n < 2 {
				t.Errorf("%d looks, want the failed one made again", n)
			}
		})
	}
}

// A space that hc says is not there has gone, and the step still runs, in bermuda's
// own: that answer needs no second look.
func TestFCStepWhoseSpaceHasGoneStillRuns(t *testing.T) {
	const runID = "20261222T140800Z-heals-verify"
	rig := newHCRig(t, runID)
	rig.writeResult("ok")
	job := hcJob()
	job.WorkspaceID = fcFlowSpace
	run, err := rig.runner.Execute(context.Background(), job, runID)
	if err != nil || run.Outcome != OutcomeDone {
		t.Fatalf("Execute: %v, outcome %q/%q", err, run.Outcome, run.ParkReason)
	}
	if line := rig.fake.CLI("run")[0].Line(); !strings.Contains(line, "--label bermuda.space=hc:vs-bermuda ") {
		t.Errorf("not in bermuda's own space: %s", line)
	}
	if n := len(rig.fake.RPC("doc.get")); n != 2 { // the look, and ensuring bermuda's own
		t.Errorf("%d looks at the record, want 2", n)
	}
}

func TestFCCancelEndsTheLookForASpace(t *testing.T) {
	const runID = "20261222T140900Z-heals-verify"
	rig := newHCRig(t, runID)
	rig.fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "core is restarting"))
	fcLong := fcLookFor
	fcLookFor = time.Minute
	t.Cleanup(func() { fcLookFor = fcLong })
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := rig.runner.spaceFor(ctx, Job{WorkspaceID: fcFlowSpace}); err == nil {
		t.Error("a space was named without an answer")
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("held for %s after the cancel", took)
	}
}

// The same misreading of a persistent job's agent: one failed look is not "there is
// no agent", and launching a second one under its name fails the run.
func TestFCPersistentAgentIsReusedAfterOneFailedLook(t *testing.T) {
	fcFastLooks(t)
	const runID = "20261222T141000Z-nightly"
	rig := newHCRig(t, runID)
	rig.writeResult("ok")
	labels := map[string]string{"bermuda.run": "earlier", "bermuda.agent": persistentAgentName("nightly")}
	rig.fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "core is restarting"),
		herdrtest.Result(runnerList(runnerTerm("t5", "live", 3, "idle", labels)))).Contains("bermuda.agent")
	rig.fake.OnRPC("terminal.get", herdrtest.Result(runnerTerm("t5", "live", 4, "idle", labels)))
	rig.fake.OnCLI("run", herdrtest.CLIError("name_taken", "a live terminal has that name"))
	job := hcJob()
	job.Persistent, job.KeepContext = true, true
	run, err := rig.runner.Execute(context.Background(), job, runID)
	if err != nil || run.Outcome != OutcomeDone || run.TabID != "hc:t5" {
		t.Errorf("Execute: %v, outcome %q/%q on %q, want the agent reused", err, run.Outcome, run.ParkReason, run.TabID)
	}
	if n := len(rig.fake.CLI("run")); n != 0 {
		t.Errorf("%d launches beside a live agent", n)
	}

	// And with no answer at all the run says why, instead of launching blind.
	rig2 := newHCRig(t, runID)
	rig2.fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "core is restarting")).Contains("bermuda.agent")
	run, err = rig2.runner.Execute(context.Background(), job, runID)
	if err == nil || !strings.Contains(err.Error(), "core is restarting") || run.Outcome != OutcomeParked {
		t.Errorf("Execute: %v, outcome %q", err, run.Outcome)
	}
	if n := len(rig2.fake.CLI("run")); n != 0 {
		t.Errorf("%d launches without knowing whether the agent is there", n)
	}
}

// S1.6: on the TUI every failed look still counts as gone, the first time.
func TestFCTUIFailedLooksStillFallBackAtOnce(t *testing.T) {
	const runID = "20261222T141100Z-nightly"
	stateDir := t.TempDir()
	if err := writeWorkspaceRecord(stateDir, workspaceRecord{ID: "w1", Label: WorkspaceLabel}); err != nil {
		t.Fatal(err)
	}
	runDir := filepath.Join(stateDir, "runs", runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeResult(runDir, Result{Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"w7", fcFlowSpace} {
		tui := &fcTUIFailingLooks{}
		r := &Runner{Herdr: tui, StateDir: stateDir, ResultPoll: 5 * time.Millisecond}
		job := hcJob()
		job.Persistent, job.WorkspaceID = true, space
		run, err := r.Execute(context.Background(), job, runID)
		if err != nil || run.Outcome != OutcomeDone {
			t.Errorf("%s: Execute: %v, outcome %q/%q", space, err, run.Outcome, run.ParkReason)
		}
		if tui.gets != 1 || strings.Join(tui.looks, " ") != space+" w1" {
			t.Errorf("%s: looked for the agent %d times and for the spaces %v, want once each", space, tui.gets, tui.looks)
		}
	}
}

// fcTUIFailingLooks is a TUI that fails to look up any agent and any space but
// bermuda's own.
type fcTUIFailingLooks struct {
	fxTUIFresh
	gets  int
	looks []string
}

func (f *fcTUIFailingLooks) AgentGet(context.Context, string) (*herdrcli.Agent, error) {
	f.gets++
	return nil, errors.New("server busy")
}

func (f *fcTUIFailingLooks) WorkspaceGet(_ context.Context, id string) (*herdr.Workspace, error) {
	f.looks = append(f.looks, id)
	if id != "w1" {
		return nil, errors.New("server busy")
	}
	return &herdr.Workspace{WorkspaceID: id, Label: WorkspaceLabel}, nil
}
