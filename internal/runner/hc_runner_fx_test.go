package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// R6 on the hc backend: relaunch a persistent agent whose terminal has
// finished; reuse one that is live, including a live one whose agent reports
// state "done" (its conversation is the point of KeepContext).

// fxFinishedRig is a runner on a fake hc where the persistent job's terminal t3
// has finished, with the labels given, and a relaunch lands t5. The agent name
// resolves to nothing live the first time and to t5 afterwards.
func fxFinishedRig(t *testing.T, runID string, finishedLabels map[string]string) *hcRig {
	t.Helper()
	rig := newHCRig(t, runID)
	rig.writeResult("ok")
	name := persistentAgentName("nightly")
	finished := runnerTerm("t3", "finished", 3, "", finishedLabels)
	relaunched := runnerTerm("t5", "live", 0, "idle", map[string]string{"bermuda.run": runID, "bermuda.agent": name})
	rig.fake.OnRPC("terminal.list", herdrtest.Replies(
		herdrtest.Result(runnerList()),
		herdrtest.Result(runnerList(relaunched)))...).Contains("bermuda.agent")
	rig.fake.OnRPC("terminal.get", herdrtest.Result(finished)).Contains(`"t3"`)
	rig.fake.OnRPC("terminal.get", herdrtest.Result(finished)).Contains(name)
	rig.fake.OnCLI("rm t3", herdrtest.Out(`{"removed":"t3"}`))
	return rig
}

// fxLines is every CLI call in the order it ran, one line each.
func fxLines(f *herdrtest.Fake) []string {
	var out []string
	for _, c := range f.CLI("") {
		out = append(out, c.Line())
	}
	return out
}

func fxIndex(lines []string, prefix string) int {
	for i, l := range lines {
		if strings.HasPrefix(l, prefix) {
			return i
		}
	}
	return -1
}

// fxAssertRelaunched checks the whole of a relaunch: t3 removed (not killed: it
// had already finished), then one fresh launch under the same name, and the job
// prompt sent to the fresh terminal only.
func fxAssertRelaunched(t *testing.T, rig *hcRig, run *Run) {
	t.Helper()
	name := persistentAgentName("nightly")
	if run.Outcome != OutcomeDone {
		t.Errorf("outcome %q/%q, want done", run.Outcome, run.ParkReason)
	}
	if run.TabID != "hc:t5" || run.PaneID != "hc:t5" || run.AgentName != name {
		t.Errorf("run recorded %q/%q as %q, want the new terminal hc:t5 as %q", run.TabID, run.PaneID, run.AgentName, name)
	}
	lines := fxLines(rig.fake)
	rm, launch := fxIndex(lines, "rm t3"), fxIndex(lines, "run ")
	if rm < 0 || launch < 0 || rm > launch {
		t.Errorf("calls %v: want rm t3 and then run", lines)
	}
	if n := len(rig.fake.CLI("run ")); n != 1 {
		t.Errorf("hc run ran %d times, want one fresh launch", n)
	} else if got := rig.fake.CLI("run ")[0].Line(); !strings.Contains(got, "--name "+name+" ") {
		t.Errorf("launch %q, want it under the same name %s", got, name)
	}
	if n := len(rig.fake.CLI("rm")); n != 1 {
		t.Errorf("hc rm ran %d times (%v), want only the finished t3", n, lines)
	}
	if n := len(rig.fake.CLI("kill")); n != 0 {
		t.Errorf("hc kill ran %d times: a finished terminal is removed, not killed", n)
	}
	sends := rig.fake.CLI("send")
	if len(sends) != 1 || sends[0].Args[1] != "t5" {
		t.Fatalf("sends = %v, want exactly the job prompt, to t5", sends)
	}
	if text := sends[0].Args[len(sends[0].Args)-1]; strings.Contains(text, "/clear") || !strings.Contains(text, "Read the file") {
		t.Errorf("sent %q, want the job prompt and no /clear", text)
	}
}

// KeepContext or not, a fresh terminal has no conversation to clear or keep.
func TestFXFinishedPersistentTerminalIsRelaunchedWithAndWithoutKeepContext(t *testing.T) {
	for _, keep := range []bool{false, true} {
		name := "clear"
		if keep {
			name = "keep context"
		}
		t.Run(name, func(t *testing.T) {
			const runID = "20261221T101000Z-nightly"
			rig := fxFinishedRig(t, runID, map[string]string{"bermuda.run": "earlier"})
			job := hcJob()
			job.Persistent, job.KeepContext = true, keep
			run, err := rig.runner.Execute(context.Background(), job, runID)
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			fxAssertRelaunched(t, rig, run)
		})
	}
}

// The relaunched agent stays: a persistent agent keeps its terminal after a
// successful run.
func TestFXRelaunchedPersistentAgentIsNotClosedAfterTheRun(t *testing.T) {
	const runID = "20261221T101100Z-nightly"
	rig := fxFinishedRig(t, runID, map[string]string{"bermuda.owned": "1"})
	job := hcJob()
	job.Persistent = true
	if _, err := rig.runner.Execute(context.Background(), job, runID); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, l := range fxLines(rig.fake) {
		if strings.HasPrefix(l, "rm t5") || strings.HasPrefix(l, "kill t5") {
			t.Errorf("the relaunched persistent agent was closed: %q", l)
		}
	}
}

// A finished terminal that bermuda did not start (no bermuda.run, no
// bermuda.owned) is never removed (S3.10). It holds no name, so the run still
// launches its own.
func TestFXFinishedTerminalBermudaDidNotStartIsLeftAloneAndTheLaunchGoesAhead(t *testing.T) {
	const runID = "20261221T101200Z-nightly"
	rig := fxFinishedRig(t, runID, nil)
	job := hcJob()
	job.Persistent = true
	run, err := rig.runner.Execute(context.Background(), job, runID)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if n := len(rig.fake.CLI("rm")) + len(rig.fake.CLI("kill")); n != 0 {
		t.Errorf("a terminal bermuda did not start was killed or removed (%v)", fxLines(rig.fake))
	}
	if n := len(rig.fake.CLI("run ")); n != 1 || run.PaneID != "hc:t5" || run.Outcome != OutcomeDone {
		t.Errorf("launches %d, run %q outcome %q: want one fresh launch and a done run", n, run.PaneID, run.Outcome)
	}
}

// When the finished terminal cannot be removed for any other reason, the run
// fails with that reason and nothing is launched over it.
func TestFXFinishedTerminalThatCannotBeRemovedFailsTheRunAndLaunchesNothing(t *testing.T) {
	const runID = "20261221T101300Z-nightly"
	rig := fxFinishedRig(t, runID, map[string]string{"bermuda.run": "earlier"})
	rig.fake.OnRPC("terminal.get", herdrtest.RPCError("unavailable", "core is restarting")).Contains(`"t3"`)
	job := hcJob()
	job.Persistent = true
	run, err := rig.runner.Execute(context.Background(), job, runID)
	if err == nil || !strings.Contains(err.Error(), "remove finished agent hc:t3") || !strings.Contains(err.Error(), "core is restarting") {
		t.Fatalf("err = %v, want remove finished agent hc:t3 with hc's reason", err)
	}
	if n := len(rig.fake.CLI("run ")); n != 0 {
		t.Errorf("hc run ran %d times after a failed removal", n)
	}
	if run.Err == nil {
		t.Error("the failure was not recorded on the run")
	}
}

// The other side: a LIVE terminal whose agent reports state "done" is reused,
// not killed. It is the same StatusDone to AgentGet, and the difference is that
// the terminal is live.
func TestFXLiveTerminalReportingDoneIsReusedWithItsConversation(t *testing.T) {
	for _, keep := range []bool{true, false} {
		name := "clear first"
		if keep {
			name = "keep context"
		}
		t.Run(name, func(t *testing.T) {
			const runID = "20261221T101400Z-nightly"
			rig := newHCRig(t, runID)
			rig.writeResult("ok")
			agent := persistentAgentName("nightly")
			liveDone := func(turn int) herdrtest.Reply {
				return herdrtest.Result(runnerTerm("t3", "live", turn, "done", map[string]string{"bermuda.run": "earlier", "bermuda.agent": agent}))
			}
			rig.fake.OnRPC("terminal.list", fxLiveDoneList(agent)).Contains("bermuda.agent")
			rig.fake.OnRPC("terminal.get", herdrtest.Replies(liveDone(3), liveDone(3), liveDone(4))...)
			job := hcJob()
			job.Persistent, job.KeepContext = true, keep

			run, err := rig.runner.Execute(context.Background(), job, runID)
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if run.TabID != "hc:t3" || run.PaneID != "hc:t3" {
				t.Errorf("run recorded %q/%q, want the live agent hc:t3 reused", run.TabID, run.PaneID)
			}
			for _, verb := range []string{"run ", "kill", "rm"} {
				if n := len(rig.fake.CLI(verb)); n != 0 {
					t.Errorf("hc %s ran %d times against a live agent (%v)", strings.TrimSpace(verb), n, fxLines(rig.fake))
				}
			}
			sends := rig.fake.CLI("send")
			wantSends := 2
			if keep {
				wantSends = 1 // a job that keeps context is not cleared
			}
			if len(sends) != wantSends {
				t.Fatalf("sends = %v, want %d", sends, wantSends)
			}
			for _, s := range sends {
				if s.Args[1] != "t3" {
					t.Errorf("sent to %v, want the live t3", s.Args)
				}
			}
			if !keep && sends[0].Args[len(sends[0].Args)-1] != "/clear" {
				t.Errorf("first send %v, want /clear", sends[0].Args)
			}
		})
	}
}

func fxLiveDoneList(agent string) herdrtest.Reply {
	return herdrtest.Result(runnerList(runnerTerm("t3", "live", 3, "done", map[string]string{"bermuda.run": "earlier", "bermuda.agent": agent})))
}

// -------------------------------------------------- the predicate and the TUI

func TestFXHCFinishedIsAFinishedHCTerminalOnly(t *testing.T) {
	cases := []struct {
		name string
		ag   *herdrcli.Agent
		want bool
	}{
		{"finished hc terminal", &herdrcli.Agent{AgentStatus: herdrcli.StatusDone, PaneID: "hc:t3"}, true},
		{"live hc terminal reporting done", &herdrcli.Agent{AgentStatus: herdrcli.StatusDone, PaneID: "hc:t3", InteractiveReady: true}, false},
		{"idle hc terminal", &herdrcli.Agent{AgentStatus: herdrcli.StatusIdle, PaneID: "hc:t3", InteractiveReady: true}, false},
		{"blocked hc terminal", &herdrcli.Agent{AgentStatus: herdrcli.StatusBlocked, PaneID: "hc:t3", InteractiveReady: true}, false},
		{"unknown hc terminal", &herdrcli.Agent{AgentStatus: herdrcli.StatusUnknown, PaneID: "hc:t3"}, false},
		{"TUI pane that is done", &herdrcli.Agent{AgentStatus: herdrcli.StatusDone, PaneID: "w1:p2"}, false},
		{"no pane id", &herdrcli.Agent{AgentStatus: herdrcli.StatusDone}, false},
		{"no agent", nil, false},
	}
	for _, tc := range cases {
		if got := fxHCFinished(tc.ag); got != tc.want {
			t.Errorf("%s: fxHCFinished = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// fxTUI is a backend whose ids are the TUI's: one persistent agent that is
// "done", answered as the TUI answers it. Anything the runner calls that the
// test did not expect is a nil dereference, which fails the test loudly.
type fxTUI struct {
	herdr.Backend
	launches, closes, prompts []string
}

func (f *fxTUI) AgentGet(context.Context, string) (*herdrcli.Agent, error) {
	return &herdrcli.Agent{PaneID: "w1:p2", TabID: "w1:t2", AgentStatus: herdrcli.StatusDone}, nil
}
func (f *fxTUI) AgentPrompt(_ context.Context, target, text string, _ time.Duration) (herdrcli.AgentStatus, error) {
	f.prompts = append(f.prompts, target+": "+text)
	return herdrcli.StatusDone, nil
}
func (f *fxTUI) AgentRead(context.Context, string) (string, error) { return "transcript", nil }
func (f *fxTUI) ReportPaneMetadata(context.Context, string, string, herdrcli.PaneMetadata) error {
	return nil
}
func (f *fxTUI) TabClose(_ context.Context, id string) error {
	f.closes = append(f.closes, id)
	return nil
}
func (f *fxTUI) Launch(_ context.Context, spec herdr.LaunchSpec) (*herdr.Launched, error) {
	f.launches = append(f.launches, spec.AgentName)
	return nil, nil
}

// S1.6: the TUI backend is untouched. A persistent TUI agent that is "done" is
// reused exactly as before: not closed, not relaunched.
func TestFXTUIPersistentAgentThatIsDoneIsStillReused(t *testing.T) {
	const runID = "20261221T101500Z-nightly"
	stateDir := t.TempDir()
	tui := &fxTUI{}
	r := &Runner{Herdr: tui, StateDir: stateDir, ResultPoll: 5 * time.Millisecond, StartTimeout: time.Second}
	runDir := filepath.Join(stateDir, "runs", runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeResult(runDir, Result{Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	job := hcJob()
	job.Persistent, job.KeepContext = true, true

	run, err := r.Execute(context.Background(), job, runID)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if len(tui.launches) != 0 || len(tui.closes) != 0 {
		t.Errorf("TUI agent was relaunched or closed: launches %v, closes %v", tui.launches, tui.closes)
	}
	if run.PaneID != "w1:p2" || len(tui.prompts) != 1 || !strings.HasPrefix(tui.prompts[0], persistentAgentName("nightly")+": ") {
		t.Errorf("run %q, prompts %v: want the existing agent prompted once", run.PaneID, tui.prompts)
	}
}

// ---------------------------------------------------------------- R10 OnLaunch

// The hook the command layer persists the run's tab and agent name with: called
// once the agent exists, before anything is sent to it.

type fxLaunchSeen struct {
	calls             int
	tab, pane, name   string
	promptsAtThatTime int
}

func TestFXOnLaunchRunsRightAfterLaunchAndBeforeTheFirstPromptOnHC(t *testing.T) {
	const runID = "20261221T102000Z-nightly"
	rig := newHCRig(t, runID)
	rig.writeResult("ok")
	var seen fxLaunchSeen
	var launchesThen int
	rig.runner.OnLaunch = func(_ context.Context, run *Run) {
		seen.calls++
		seen.tab, seen.pane, seen.name = run.TabID, run.PaneID, run.AgentName
		seen.promptsAtThatTime = len(rig.fake.CLI("send"))
		launchesThen = len(rig.fake.CLI("run "))
	}
	run, err := rig.runner.Execute(context.Background(), hcJob(), runID)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if seen.calls != 1 {
		t.Fatalf("OnLaunch ran %d times, want once", seen.calls)
	}
	if seen.tab != "hc:t5" || seen.pane != "hc:t5" || seen.name != agentName("nightly", runID) || seen.name != run.AgentName {
		t.Errorf("OnLaunch saw tab %q pane %q name %q, want hc:t5 and %q", seen.tab, seen.pane, seen.name, agentName("nightly", runID))
	}
	if seen.promptsAtThatTime != 0 || launchesThen != 1 {
		t.Errorf("at the hook: %d prompts sent, %d launches; want it after the launch and before the first prompt", seen.promptsAtThatTime, launchesThen)
	}
}

// A launch that did not produce an agent has nothing to record.
func TestFXOnLaunchIsNotCalledWhenTheLaunchFails(t *testing.T) {
	const runID = "20261221T102100Z-nightly"
	rig := newHCRig(t, runID)
	rig.fake.OnCLI("run", herdrtest.CLIError("name_taken", "a live terminal is already named x"))
	calls := 0
	rig.runner.OnLaunch = func(context.Context, *Run) { calls++ }
	if _, err := rig.runner.Execute(context.Background(), hcJob(), runID); err == nil {
		t.Fatal("Execute succeeded with a launch that failed")
	}
	if calls != 0 {
		t.Errorf("OnLaunch ran %d times for a launch that failed", calls)
	}
}

// A persistent job that reuses its live agent has one too, from the start.
func TestFXOnLaunchSeesTheReusedPersistentAgent(t *testing.T) {
	const runID = "20261221T102200Z-nightly"
	rig := newHCRig(t, runID)
	rig.writeResult("ok")
	name := persistentAgentName("nightly")
	live := runnerTerm("t5", "live", 3, "idle", map[string]string{"bermuda.run": "earlier", "bermuda.agent": name})
	rig.fake.OnRPC("terminal.list", herdrtest.Result(runnerList(live))).Contains("bermuda.agent")
	rig.fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(runnerTerm("t5", "live", 3, "idle", nil)),
		herdrtest.Result(runnerTerm("t5", "live", 4, "idle", nil)))...)
	var seen fxLaunchSeen
	rig.runner.OnLaunch = func(_ context.Context, run *Run) {
		seen.calls++
		seen.tab, seen.name = run.TabID, run.AgentName
		seen.promptsAtThatTime = len(rig.fake.CLI("send"))
	}
	job := hcJob()
	job.Persistent, job.KeepContext = true, true
	if _, err := rig.runner.Execute(context.Background(), job, runID); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if seen.calls != 1 || seen.tab != "hc:t5" || seen.name != name || seen.promptsAtThatTime != 0 {
		t.Errorf("OnLaunch saw %+v, want one call with hc:t5 as %q before any prompt", seen, name)
	}
}

// fxTUIFresh is a TUI-style backend that launches a new agent: ids are the
// TUI's (w1:p2, w1:t2), and Launch is the one call that makes the tab.
type fxTUIFresh struct {
	fxTUI
	events []string
}

func (f *fxTUIFresh) Launch(_ context.Context, spec herdr.LaunchSpec) (*herdr.Launched, error) {
	f.events = append(f.events, "launch")
	return &herdr.Launched{PaneID: "w1:p2", TabID: "w1:t2"}, nil
}
func (f *fxTUIFresh) WorkspaceGet(_ context.Context, id string) (*herdrcli.Workspace, error) {
	return &herdrcli.Workspace{WorkspaceID: id}, nil
}
func (f *fxTUIFresh) AgentPrompt(ctx context.Context, target, text string, d time.Duration) (herdrcli.AgentStatus, error) {
	f.events = append(f.events, "prompt")
	return f.fxTUI.AgentPrompt(ctx, target, text, d)
}

// Both backends: the same hook, the same moment.
func TestFXOnLaunchRunsRightAfterLaunchAndBeforeTheFirstPromptOnTheTUI(t *testing.T) {
	const runID = "20261221T102300Z-nightly"
	stateDir := t.TempDir()
	tui := &fxTUIFresh{}
	r := &Runner{Herdr: tui, StateDir: stateDir, ResultPoll: 5 * time.Millisecond, StartTimeout: time.Second}
	runDir := filepath.Join(stateDir, "runs", runID)
	if err := os.MkdirAll(runDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeResult(runDir, Result{Status: "ok"}); err != nil {
		t.Fatal(err)
	}
	var seen fxLaunchSeen
	var eventsThen []string
	r.OnLaunch = func(_ context.Context, run *Run) {
		seen.calls++
		seen.tab, seen.pane, seen.name = run.TabID, run.PaneID, run.AgentName
		eventsThen = append([]string{}, tui.events...)
	}
	job := hcJob()
	job.WorkspaceID = "w1"
	if _, err := r.Execute(context.Background(), job, runID); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if seen.calls != 1 || seen.tab != "w1:t2" || seen.pane != "w1:p2" || seen.name != agentName("nightly", runID) {
		t.Errorf("OnLaunch saw %+v, want one call with the TUI's w1:t2 / w1:p2", seen)
	}
	if len(eventsThen) != 1 || eventsThen[0] != "launch" {
		t.Errorf("events at the hook = %v, want only the launch: the prompt comes after", eventsThen)
	}
}

// With no hook set, nothing changes.
func TestFXNoOnLaunchHookIsNoChange(t *testing.T) {
	const runID = "20261221T102400Z-nightly"
	rig := newHCRig(t, runID)
	rig.writeResult("ok")
	run, err := rig.runner.Execute(context.Background(), hcJob(), runID)
	if err != nil || run.Outcome != OutcomeDone {
		t.Fatalf("Execute: %v, outcome %q", err, run.Outcome)
	}
}
