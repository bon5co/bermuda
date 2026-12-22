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

// Fix round A on the runner: what the review tests rv1 to rv5 leave open.

// faAgentIs makes t5 the given terminal for every later look, by name or address.
// It returns a function that puts it into play.
func (r *hcRig) faAgentIs(term string) (now func()) {
	r.t.Helper()
	list := r.fake.OnRPC("terminal.list", herdrtest.Result(runnerList(term))).Contains("bermuda.agent").FaHeld()
	get := r.fake.OnRPC("terminal.get", herdrtest.Result(term)).FaHeld()
	return func() { list(); get() }
}

// faAfterFirstSend runs steps, each after its delay, once the first send has
// returned. wait joins it.
type faStep struct {
	after time.Duration
	do    func()
}

func (r *hcRig) faAfterFirstSend(steps ...faStep) (wait func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 1000 && len(r.fake.CLI("send")) == 0; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		for _, s := range steps {
			time.Sleep(s.after)
			s.do()
		}
	}()
	return func() { <-done }
}

const faSwallowed = `{"started":false,"status":"idle","turn":0}`

// R19: an agent that begins late has the prompt, and must never be typed a second
// one. 3 s is inside the window AgentPrompt allows; 6 s is after it, when the
// prompt has been called stalled and the runner is pausing before it resends. A
// turn that has come and gone in that pause leaves no status to see it by.
func TestFAPromptThatStartedLateIsNeverSentTwice(t *testing.T) {
	for name, tc := range map[string]struct{ starts, lasts time.Duration }{
		"begins 3s late": {3 * time.Second, time.Second},
		"begins 6s late": {6 * time.Second, 3 * time.Second},
		"begins 5.5s late and is over in a moment": {5500 * time.Millisecond, 100 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const runID = "20261222T110000Z-nightly"
			rig := newHCRig(t, runID)
			rig.writeResult("ok")
			labels := map[string]string{"bermuda.run": runID}
			rig.faAgentIs(runnerTerm("t5", "live", 0, "idle", labels))()
			working := rig.faAgentIs(runnerTerm("t5", "live", 0, "working", labels))
			ended := rig.faAgentIs(runnerTerm("t5", "live", 1, "done", labels))
			rig.fake.OnCLI("send", herdrtest.Out(faSwallowed))
			rig.fake.OnCLI("wait", herdrtest.Out("{}"))
			wait := rig.faAfterFirstSend(faStep{tc.starts, working}, faStep{tc.lasts, ended})

			run, err := rig.runner.Execute(context.Background(), hcJob(), runID)
			took := run.EndedAt.Sub(run.StartedAt)
			wait()
			if err != nil || run.Outcome != OutcomeDone {
				t.Errorf("Execute: %v, outcome %q/%q", err, run.Outcome, run.ParkReason)
			}
			if n := len(rig.fake.CLI("send")); n != 1 {
				t.Errorf("the agent was typed %d prompts, want 1: it had begun on the first", n)
			}
			if took < tc.starts+tc.lasts {
				t.Errorf("settled after %s, before the turn that began at %s was over", took, tc.starts)
			}
		})
	}
}

// And one that never begins is sent again, which is what the stall is for.
func TestFASwallowedPromptIsSentAgain(t *testing.T) {
	const runID = "20261222T110100Z-nightly"
	rig := newHCRig(t, runID)
	rig.writeResult("ok")
	labels := map[string]string{"bermuda.run": runID}
	rig.faAgentIs(runnerTerm("t5", "live", 0, "idle", labels))()
	ended := rig.faAgentIs(runnerTerm("t5", "live", 1, "idle", labels))
	rig.fake.OnCLI("send", herdrtest.Out(faSwallowed), herdrtest.Out(`{"started":true,"status":"idle","turn":0}`))
	rig.fake.OnCLI("wait", herdrtest.Out("{}"))
	go func() {
		for i := 0; i < 3000 && len(rig.fake.CLI("send")) < 2; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		ended()
	}()
	run, err := rig.runner.Execute(context.Background(), hcJob(), runID)
	if err != nil || run.Outcome != OutcomeDone {
		t.Errorf("Execute: %v, outcome %q/%q", err, run.Outcome, run.ParkReason)
	}
	sends := rig.fake.CLI("send")
	if len(sends) != 2 || sends[0].Line() != sends[1].Line() {
		t.Errorf("sends = %v, want the prompt and the same prompt again", sends)
	}
}

// R16: a live agent that is done is watched the way an idle one is: to the job's
// deadline when it writes nothing, and no further than a question or its exit.
func TestFALiveDoneAgentIsWatchedLikeAnIdleOne(t *testing.T) {
	const runID = "20261222T110200Z-nightly"
	labels := map[string]string{"bermuda.run": runID}
	done := runnerTerm("t5", "live", 1, "done", labels)
	for name, tc := range map[string]struct {
		then    string // what t5 becomes, half a second after the prompt; "" is no change
		timeout time.Duration
		want    ParkReason
		within  time.Duration
	}{
		"writes nothing": {"", 1500 * time.Millisecond, ParkNoResult, time.Minute},
		"asks something": {runnerTerm("t5", "live", 2, "blocked", labels), time.Minute, ParkBlocked, 20 * time.Second},
		"exits":          {runnerTerm("t5", "finished", 1, "", labels), time.Minute, ParkNoResult, 20 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newHCRig(t, runID)
			rig.fake.OnRPC("terminal.list",
				herdrtest.Result(runnerList(runnerTerm("t5", "live", 0, "idle", labels))),
				herdrtest.Result(runnerList(done))).Contains("bermuda.agent")
			rig.fake.OnRPC("terminal.get", herdrtest.Result(done))
			steps := []faStep{}
			if tc.then != "" {
				steps = append(steps, faStep{500 * time.Millisecond, rig.faAgentIs(tc.then)})
			}
			wait := rig.faAfterFirstSend(steps...)
			job := hcJob()
			job.Timeout = tc.timeout
			start := time.Now()
			run, _ := rig.runner.Execute(context.Background(), job, runID)
			took := time.Since(start)
			wait()
			if run.Outcome != OutcomeParked || run.ParkReason != tc.want {
				t.Errorf("outcome %q/%q, want parked/%s", run.Outcome, run.ParkReason, tc.want)
			}
			if tc.then == "" && took < tc.timeout {
				t.Errorf("given up on after %s of its %s", took, tc.timeout)
			}
			if took > tc.within {
				t.Errorf("held for %s", took)
			}
		})
	}
}

// S1.6: on the TUI done is a session that exited, and the run ends on it without
// another question to herdr.
func TestFATUIDoneStillEndsTheRunAtOnce(t *testing.T) {
	tui := &faTUICountsGets{}
	r := &Runner{Herdr: tui, StateDir: t.TempDir(), ResultPoll: 5 * time.Millisecond}
	run := idleRun(t)
	start := time.Now()
	got, _ := r.promptAndClassify(context.Background(), run, Job{ID: "build", Timeout: 5 * time.Second}, run.RunDir)
	if got.Outcome != OutcomeParked || got.ParkReason != ParkNoResult {
		t.Errorf("outcome %q/%q, want parked/no_result", got.Outcome, got.ParkReason)
	}
	if took := time.Since(start); tui.gets != 0 || took > 3*time.Second {
		t.Errorf("%d lookups in %s after a done agent, want none and no wait", tui.gets, took)
	}
}

type faTUICountsGets struct {
	fxTUI
	gets int
}

func (f *faTUICountsGets) AgentGet(ctx context.Context, target string) (*herdrcli.Agent, error) {
	f.gets++
	return f.fxTUI.AgentGet(ctx, target)
}

// The TUI's own refusals are not hc's: a herdr error that happens to be about a
// blocked agent goes the way it always went.
func TestFAOnlyHCRefusalsAreRefusals(t *testing.T) {
	for _, err := range []error{nil, errors.New("blocked"), &herdrcli.Error{Code: "blocked"}, &herdrcli.Error{Code: "agent_blocked"},
		&herdr.CallError{Kind: "unavailable"}, &herdr.CallError{Kind: "not_found"}} {
		if status, refused := faRefusedPrompt(err); refused {
			t.Errorf("%v read as a refusal (%s)", err, status)
		}
	}
}

// R19 holds for every send of the runner's, /clear included: a reused agent that
// went to a dialog, or ended, after it was looked at is not prompted uncleared.
func TestFARefusedClearEndsTheRunWithoutPromptingTheAgent(t *testing.T) {
	const runID = "20261222T110300Z-nightly"
	for kind, tc := range map[string]struct {
		park   ParkReason
		status herdrcli.AgentStatus
	}{
		"blocked":  {ParkBlocked, herdrcli.StatusBlocked},
		"finished": {ParkNoResult, herdrcli.StatusDone},
	} {
		t.Run(kind, func(t *testing.T) {
			rig := newHCRig(t, runID)
			name := persistentAgentName("nightly")
			rig.faAgentIs(runnerTerm("t5", "live", 3, "idle", map[string]string{"bermuda.run": "earlier", "bermuda.agent": name}))()
			rig.fake.OnCLI("send", herdrtest.CLIError(kind, "t5 is "+kind))
			job := hcJob()
			job.Persistent, job.Timeout = true, 30*time.Second

			start := time.Now()
			run, err := rig.runner.Execute(context.Background(), job, runID)
			if err != nil {
				t.Errorf("Execute: %v", err)
			}
			if run.Outcome != OutcomeParked || run.ParkReason != tc.park || run.Status != tc.status {
				t.Errorf("outcome %q/%q status %q, want parked/%s %s", run.Outcome, run.ParkReason, run.Status, tc.park, tc.status)
			}
			sends := rig.fake.CLI("send")
			if len(sends) != 1 || sends[0].Line() != "send t5 -- /clear" {
				t.Errorf("sends = %v, want the one /clear", sends)
			}
			if took := time.Since(start); took > 15*time.Second {
				t.Errorf("held for %s", took)
			}
			if run.EndedAt.IsZero() {
				t.Error("no end time")
			}
		})
	}
}

// R23: the context that is cancelled in the middle of a launch is the one the
// runner would close with. The terminal the core had started goes all the same.
func TestFALaunchCutByACancelLeavesNoTerminalBehind(t *testing.T) {
	const runID = "20261222T110400Z-nightly"
	rig := newHCRig(t, runID)
	rig.runner.Herdr.(*herdr.HC).CallTimeout = 30 * time.Second
	rig.runner.StartTimeout = 30 * time.Second
	rig.fake.OnCLI("run", herdrtest.Hang())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for i := 0; i < 1000 && len(rig.fake.CLI("run")) == 0; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	run, err := rig.runner.Execute(ctx, hcJob(), runID)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want the cancellation", err)
	}
	if k, rm := len(rig.fake.CLI("kill t5")), len(rig.fake.CLI("rm t5")); k != 1 || rm != 1 {
		t.Errorf("kill %d, rm %d, want the terminal the core had started closed", k, rm)
	}
	if run.TabID != "" {
		t.Errorf("the run still names %s, which is gone", run.TabID)
	}
}

// R17 end to end with a budget to spare: the refused agent is watched like an idle
// one, and the park says why.
func TestFAQuotaRefusalCarriesTheUsageLimitNote(t *testing.T) {
	const runID = "20261222T110500Z-nightly"
	rig := newHCRig(t, runID)
	labels := map[string]string{"bermuda.run": runID}
	rig.faAgentIs(runnerTerm("t5", "live", 0, "idle", labels))()
	refused := rig.faAgentIs(runnerTerm("t5", "live", 1, "error", labels))
	rig.fake.OnCLI("send", herdrtest.Out(`{"started":true,"status":"idle","turn":0}`))
	rig.fake.OnCLI("wait", herdrtest.Out("{}"))
	rig.fake.OnCLI("read", herdrtest.Out("You've hit your weekly limit · resets 2pm (Asia/Tokyo) /upgrade"))
	wait := rig.faAfterFirstSend(faStep{0, refused})
	job := hcJob()
	job.Timeout = 2 * time.Second
	run, _ := rig.runner.Execute(context.Background(), job, runID)
	wait()
	if run.Outcome != OutcomeParked || run.ParkReason != ParkNoResult || run.Status != herdrcli.StatusIdle {
		t.Errorf("outcome %q/%q status %q, want parked/no_result idle", run.Outcome, run.ParkReason, run.Status)
	}
	if !strings.Contains(run.Note(), "weekly limit") {
		t.Errorf("note %q does not say the quota refused it", run.Note())
	}
	if b, err := os.ReadFile(filepath.Join(rig.runDir, ErrFile)); err != nil || !strings.Contains(string(b), "weekly limit") {
		t.Errorf("%s = %q, %v", ErrFile, b, err)
	}
}
