package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr"
	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// The runner on the hc backend, end to end against the fake hc: Execute drives
// herdr.HC, and herdr.HC drives a stub that answers from a script. The real
// herdr-core is never reached.

type hcRig struct {
	t      *testing.T
	fake   *herdrtest.Fake
	runner *Runner
	runDir string
}

const runnerStarted = `{"address":"t5","agent":"env","cwd":"/work","name":"x","state":"live","turn":0}`

func runnerTerm(addr, state string, turn int, status string, labels map[string]string) string {
	m := map[string]any{"address": addr, "state": state, "turn": turn, "cwd": "/work", "labels": labels, "status": nil}
	if labels == nil {
		m["labels"] = map[string]string{}
	}
	if status != "" {
		m["status"] = map[string]string{"app": "claude-code", "state": status}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func runnerList(terms ...string) string {
	return `{"hidden_finished":0,"machines":[],"terminals":[` + strings.Join(terms, ",") + `]}`
}

// newHCRig is a runner on a fake hc where everything works: no anchor, a
// bermuda-spaces document that is empty, a launch that starts t5, and a terminal
// that is already idle past turn 0 by the time anyone looks.
func newHCRig(t *testing.T, runID string) *hcRig {
	t.Helper()
	fake := herdrtest.NewHC(t)
	hc := &herdr.HC{
		Bin: fake.Bin(), AppBin: "/nonexistent/herdr-app", CallTimeout: 5 * time.Second,
		SendRetryEvery: 10 * time.Millisecond, SendRetryFor: 60 * time.Millisecond, SendTotal: 500 * time.Millisecond,
	}
	stateDir := t.TempDir()
	rig := &hcRig{t: t, fake: fake, runner: &Runner{Herdr: hc, StateDir: stateDir, ResultPoll: 5 * time.Millisecond, StartTimeout: 5 * time.Second}}
	rig.runDir = filepath.Join(stateDir, "runs", runID)

	fake.OnRPC("doc.get", herdrtest.Result(`{"value":null,"version":0}`))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":1}`))
	fake.OnRPC("terminal.list", herdrtest.Result(runnerList())).Contains("bermuda.anchor")
	fake.OnRPC("terminal.list", herdrtest.Result(runnerList(runnerTerm("t5", "live", 0, "idle", map[string]string{"bermuda.run": runID})))).Contains("bermuda.agent")
	fake.OnRPC("terminal.get", herdrtest.Result(runnerTerm("t5", "live", 1, "idle", map[string]string{"bermuda.run": runID})))
	fake.OnRPC("terminal.label", herdrtest.Result(runnerTerm("t5", "live", 1, "idle", nil)))
	fake.OnCLI("run", herdrtest.Out(runnerStarted))
	fake.OnCLI("send", herdrtest.Out(`{"started":true,"turn":1}`))
	fake.OnCLI("read", herdrtest.Out("the transcript"))
	fake.OnCLI("kill", herdrtest.Out(runnerTerm("t5", "finished", 1, "", nil)))
	fake.OnCLI("rm", herdrtest.Out(`{"removed":"t5"}`))
	return rig
}

func (r *hcRig) writeResult(status string) {
	r.t.Helper()
	if err := os.MkdirAll(r.runDir, 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := writeResult(r.runDir, Result{Status: status, Note: "from the agent"}); err != nil {
		r.t.Fatal(err)
	}
}

// labelPhases is every bermuda.state label set, sorted: the order they were set
// in is not asserted, because herdrtest lists its recorded processes as strings
// and so puts the tenth before the second (reported as a RULING: the kit is f0's).
func (r *hcRig) labelPhases() []string {
	r.t.Helper()
	var out []string
	for _, c := range r.fake.RPC("terminal.label") {
		var labels map[string]string
		if err := c.Param("labels", &labels); err != nil {
			r.t.Fatal(err)
		}
		if s, ok := labels["bermuda.state"]; ok {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

func hcJob() Job {
	return Job{ID: "nightly", Prompt: "do it", CWD: "/work", Kind: "claude", Env: map[string]string{"EXTRA": "1"}}
}

// A plain job on hc: its space is bermuda's virtual one, the agent is one
// headless hc run carrying that space as a label, the prompt goes in with hc
// send, the run settles on the turn, the result is read from result.json, the
// transcript is archived and the terminal is killed and removed.
func TestHCRunOfAPlainJobEndToEnd(t *testing.T) {
	const runID = "20261221T100000Z-nightly"
	rig := newHCRig(t, runID)
	rig.writeResult("ok")

	run, err := rig.runner.Execute(context.Background(), hcJob(), runID)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if run.Outcome != OutcomeDone || run.ParkReason != "" {
		t.Fatalf("outcome %q/%q, want done", run.Outcome, run.ParkReason)
	}
	if run.TabID != "hc:t5" || run.PaneID != "hc:t5" {
		t.Errorf("run recorded tab %q pane %q, want hc:t5 for both (reconcile reads the prefix)", run.TabID, run.PaneID)
	}
	if run.AgentName != agentName("nightly", runID) {
		t.Errorf("agent name %q", run.AgentName)
	}

	runs := rig.fake.CLI("run")
	if len(runs) != 1 {
		t.Fatalf("hc run called %d times, want 1", len(runs))
	}
	line := runs[0].Line()
	for _, want := range []string{
		"run --bg --outlive-parent --no-notify --name " + run.AgentName + " --cwd /work",
		"--label bermuda.run=" + runID + " --label bermuda.job=nightly --label bermuda.agent=" + run.AgentName,
		"--label bermuda.space=hc:vs-bermuda", // S3.2a with S3.2b: the job's ensured space
		" -- env BERMUDA_JOB_ID=nightly BERMUDA_RUN_DIR=" + rig.runDir + " EXTRA=1 claude --add-dir " + rig.runDir,
	} {
		if !strings.Contains(line, want) {
			t.Errorf("hc run line lacks %q:\n%s", want, line)
		}
	}
	if strings.Contains(line, "--parent") {
		t.Errorf("--parent with no anchor: %s", line)
	}

	// S3.2b: bermuda's space is the virtual one, recorded in the document.
	if sets := rig.fake.RPC("doc.set"); len(sets) != 1 || !strings.Contains(string(sets[0].Params), "hc:vs-bermuda") {
		t.Errorf("doc.set calls %v, want one recording hc:vs-bermuda", sets)
	}
	if _, err := os.Stat(filepath.Join(rig.runner.StateDir, "workspace.json")); !os.IsNotExist(err) {
		t.Errorf("workspace.json written under hc (%v): it belongs to the TUI backend", err)
	}

	// The prompt is the one line pointing at prompt.md, typed with hc send.
	sends := rig.fake.CLI("send")
	if len(sends) != 1 || !strings.HasPrefix(sends[0].Line(), "send t5 -- Read the file "+filepath.Join(rig.runDir, "prompt.md")) {
		t.Errorf("sends = %v", sends)
	}
	if b, err := os.ReadFile(filepath.Join(rig.runDir, "transcript.txt")); err != nil || string(b) != "the transcript" {
		t.Errorf("transcript = %q, %v", b, err)
	}
	// S3.9: labelled while it runs and again with the outcome.
	if got := strings.Join(rig.labelPhases(), "|"); got != "done|running" {
		t.Errorf("state labels = %q, want running and then done (one each)", got)
	}
	// S3.10: a clean run's terminal is killed, then removed.
	if k, rm := len(rig.fake.CLI("kill t5")), len(rig.fake.CLI("rm t5")); k != 1 || rm != 1 {
		t.Errorf("kill %d, rm %d, want one each", k, rm)
	}
}

// A run that is not clean keeps its terminal for a human, as the TUI backend
// keeps its tab.
func TestHCParkedRunKeepsItsTerminal(t *testing.T) {
	const runID = "20261221T100100Z-nightly"
	rig := newHCRig(t, runID)
	job := hcJob()
	job.Timeout = 300 * time.Millisecond // the budget the idle watch waits for result.json

	run, err := rig.runner.Execute(context.Background(), job, runID)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if run.Outcome != OutcomeParked || run.ParkReason != ParkNoResult {
		t.Fatalf("outcome %q/%q, want parked/no_result", run.Outcome, run.ParkReason)
	}
	if n := len(rig.fake.CLI("kill")) + len(rig.fake.CLI("rm")); n != 0 {
		t.Errorf("a parked run's terminal was killed or removed (%d calls)", n)
	}
	if got := strings.Join(rig.labelPhases(), "|"); got != "parked: no_result|running" {
		t.Errorf("state labels = %q, want running and then the park reason (one each)", got)
	}
}

// A blocked agent is parked as blocked: the prompt settles on it and the runner
// reads it from the status, not as a timeout.
func TestHCBlockedAgentParksBlocked(t *testing.T) {
	const runID = "20261221T100200Z-nightly"
	rig := newHCRig(t, runID)
	rig.fake.OnRPC("terminal.get", herdrtest.Result(runnerTerm("t5", "live", 1, "blocked", map[string]string{"bermuda.run": runID})))
	rig.fake.OnRPC("terminal.list", herdrtest.Result(runnerList(runnerTerm("t5", "live", 0, "idle", map[string]string{"bermuda.run": runID})))).Contains("bermuda.agent")

	run, _ := rig.runner.Execute(context.Background(), hcJob(), runID)
	if run.Outcome != OutcomeParked || run.ParkReason != ParkBlocked || run.Status != herdrcli.StatusBlocked {
		t.Fatalf("outcome %q/%q status %q, want parked/blocked", run.Outcome, run.ParkReason, run.Status)
	}
	if n := len(rig.fake.CLI("kill")); n != 0 {
		t.Error("a blocked agent's terminal was killed: a human has to answer it")
	}
}

// S3.2: a name that a live terminal already holds fails the run as "create
// tab: ...", with nothing to close and nothing renamed.
func TestHCNameClashFailsTheRunAndClosesNothing(t *testing.T) {
	const runID = "20261221T100300Z-nightly"
	rig := newHCRig(t, runID)
	rig.fake.OnCLI("run", herdrtest.CLIError("name_taken", `a live terminal is already named "x"`))

	run, err := rig.runner.Execute(context.Background(), hcJob(), runID)
	if err == nil || !strings.HasPrefix(err.Error(), "create tab: ") {
		t.Fatalf("err = %v, want create tab: ...", err)
	}
	if run.TabID != "" || run.PaneID != "" {
		t.Errorf("run claims tab %q pane %q for a launch that made none", run.TabID, run.PaneID)
	}
	if n := len(rig.fake.CLI("run")); n != 1 {
		t.Errorf("hc run called %d times, want 1 (no rename, no retry)", n)
	}
	if n := len(rig.fake.CLI("kill")) + len(rig.fake.CLI("rm")) + len(rig.fake.CLI("send")); n != 0 {
		t.Errorf("%d kill/rm/send calls after a launch that failed", n)
	}
}

// S3.5: a send that could not be typed is agent_prompt_stalled and the runner
// sends again; the second send going through is a normal run.
func TestHCStalledPromptIsSentAgain(t *testing.T) {
	const runID = "20261221T100400Z-nightly"
	rig := newHCRig(t, runID)
	rig.writeResult("ok")
	// One attempt per send: the retry window is shorter than the pause between
	// attempts. The first is refused as still starting; the runner's resend works.
	rig.runner.Herdr.(*herdr.HC).SendRetryFor = 5 * time.Millisecond
	rig.fake.OnCLI("send", herdrtest.Replies(
		herdrtest.CLIError("unavailable", "t5 is still starting: its output has not settled"),
		herdrtest.Out(`{"started":true,"turn":1}`))...)

	run, err := rig.runner.Execute(context.Background(), hcJob(), runID)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if run.Outcome != OutcomeDone {
		t.Fatalf("outcome %q/%q after a resend", run.Outcome, run.ParkReason)
	}
	if n := len(rig.fake.CLI("send")); n != 2 {
		t.Errorf("send called %d times, want the refused one and the resend", n)
	}
}

// S3.5: a deadline is the timeout class, carrying the last status.
func TestHCSlowAgentIsParkedTimeout(t *testing.T) {
	const runID = "20261221T100500Z-nightly"
	rig := newHCRig(t, runID)
	rig.fake.OnRPC("terminal.get", herdrtest.Result(runnerTerm("t5", "live", 1, "working", map[string]string{"bermuda.run": runID})))
	rig.fake.OnCLI("wait", herdrtest.Out("{}"))
	job := hcJob()
	job.Timeout = 300 * time.Millisecond

	run, _ := rig.runner.Execute(context.Background(), job, runID)
	if run.Outcome != OutcomeParked || run.ParkReason != ParkTimeout {
		t.Fatalf("outcome %q/%q, want parked/timeout", run.Outcome, run.ParkReason)
	}
	if n := len(rig.fake.CLI("kill")); n != 0 {
		t.Error("a timed-out agent was killed")
	}
}

// The ids come back as hc:tN and the runner's later calls (AgentRead by name,
// TabClose by id) reach the right terminal, a reused persistent agent included.
func TestHCPersistentAgentIsReusedByNameAndKeepsItsTerminal(t *testing.T) {
	const runID = "20261221T100600Z-nightly"
	rig := newHCRig(t, runID)
	rig.writeResult("ok")
	name := persistentAgentName("nightly")
	live := runnerTerm("t5", "live", 3, "idle", map[string]string{"bermuda.run": "earlier", "bermuda.agent": name})
	rig.fake.OnRPC("terminal.list", herdrtest.Result(runnerList(live))).Contains("bermuda.agent")
	rig.fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(runnerTerm("t5", "live", 3, "idle", nil)), // /clear: resolved turn 3
		herdrtest.Result(runnerTerm("t5", "live", 3, "idle", nil)), // /clear changes nothing: the prompt times out and is treated as cleared
		herdrtest.Result(runnerTerm("t5", "live", 4, "idle", nil)), // the job prompt settles at turn 4
	)...)
	job := hcJob()
	job.Persistent = true

	run, err := rig.runner.Execute(context.Background(), job, runID)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if run.TabID != "hc:t5" || run.PaneID != "hc:t5" || run.AgentName != name {
		t.Errorf("run recorded %q/%q as %q, want the reused agent hc:t5 as %q", run.TabID, run.PaneID, run.AgentName, name)
	}
	if n := len(rig.fake.CLI("run")); n != 0 {
		t.Errorf("a live persistent agent was launched again (%d hc run calls)", n)
	}
	if n := len(rig.fake.CLI("kill")); n != 0 {
		t.Errorf("a persistent agent's terminal was killed")
	}
}

// ---------------------------------------------------------------------------
// RULING pending (reported to bm-orch): a persistent job's terminal that
// finished and was never removed. S3.6 makes a finished terminal done (so that
// watchIdle ends), and ExecuteIn reuses any persistent agent that is not
// blocked, so the finished one is "reused": the /clear send is refused with kind
// "finished", the run fails, and so does every later run, since nothing ever
// launches the agent again. This pins what happens today so a ruling can
// change it deliberately.
func TestHCPersistentFinishedTerminalIsReusedAndFails_RulingPending(t *testing.T) {
	const runID = "20261221T100700Z-nightly"
	rig := newHCRig(t, runID)
	name := persistentAgentName("nightly")
	rig.fake.OnRPC("terminal.list", herdrtest.Result(runnerList())).Contains("bermuda.agent")
	rig.fake.OnRPC("terminal.get", herdrtest.Result(runnerTerm("t5", "finished", 3, "", map[string]string{"bermuda.run": "earlier", "bermuda.agent": name})))
	rig.fake.OnCLI("send", herdrtest.CLIError("finished", "t5 has finished"))
	job := hcJob()
	job.Persistent = true

	run, err := rig.runner.Execute(context.Background(), job, runID)
	if err == nil || !strings.Contains(err.Error(), "clear agent") {
		t.Fatalf("err = %v, want the failed /clear of a finished terminal", err)
	}
	if run.TabID != "hc:t5" {
		t.Errorf("run.TabID = %q", run.TabID)
	}
	if n := len(rig.fake.CLI("run")); n != 0 {
		t.Errorf("hc run called %d times: today a finished persistent terminal is never launched again", n)
	}
}

// ------------------------------------------------------------ S3.2b workspace

// EnsureWorkspace under hc is the virtual space, ensured in the bermuda-spaces
// document, and nothing else: no window space, no record file, no lock.
func TestEnsureWorkspaceUnderHCIsTheVirtualBermudaSpace(t *testing.T) {
	fake := herdrtest.NewHC(t)
	hc := &herdr.HC{Bin: fake.Bin(), AppBin: "/nonexistent/herdr-app", CallTimeout: 5 * time.Second}
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":null,"version":0}`))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":1}`))
	stateDir := t.TempDir()

	ws, err := EnsureWorkspace(context.Background(), hc, stateDir, "/work")
	if err != nil {
		t.Fatalf("EnsureWorkspace: %v", err)
	}
	if ws.WorkspaceID != "hc:vs-bermuda" || !IsWorkspaceLabel(ws.Label) {
		t.Errorf("workspace = %+v, want hc:vs-bermuda labelled Bermuda", ws)
	}
	entries, _ := os.ReadDir(stateDir)
	if len(entries) != 0 {
		t.Errorf("state dir has %d entries after an hc ensure, want none (no workspace.json, no lock)", len(entries))
	}
	for _, c := range fake.Calls() {
		if !c.RPC || (c.Method != "doc.get" && c.Method != "doc.set") {
			t.Errorf("unexpected call %v: ensuring the space is the document and nothing else", c.Args)
		}
	}
}

// The TUI backend's record is not hc's: a stale workspace.json is neither read
// nor changed, so the next TUI run still finds the space it owns and does not
// make a second Bermuda space.
func TestEnsureWorkspaceUnderHCLeavesTheTUIRecordAlone(t *testing.T) {
	fake := herdrtest.NewHC(t)
	hc := &herdr.HC{Bin: fake.Bin(), AppBin: "/nonexistent/herdr-app", CallTimeout: 5 * time.Second}
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"spaces":{"hc:vs-bermuda":{"label":"Bermuda","cwd":"/w","created":"2026-12-21T00:00:00Z"}}},"version":2}`))
	stateDir := t.TempDir()
	record := `{"workspace_id":"w1R","label":"Bermuda"}`
	if err := os.WriteFile(workspaceFile(stateDir), []byte(record), 0o644); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ {
		ws, err := EnsureWorkspace(context.Background(), hc, stateDir, "/work")
		if err != nil || ws.WorkspaceID != "hc:vs-bermuda" {
			t.Fatalf("EnsureWorkspace = %+v, %v", ws, err)
		}
	}
	if got, _ := os.ReadFile(workspaceFile(stateDir)); string(got) != record {
		t.Errorf("workspace.json is now %q, want it untouched", got)
	}
	if n := len(fake.RPC("doc.set")); n != 0 {
		t.Errorf("doc.set called %d times for a space that is recorded", n)
	}
}

// With a job that names its space the runner still asks the backend for it
// first, as on the TUI; only a job with none falls to bermuda's own.
func TestHCRunWithANamedSpaceLabelsThatSpace(t *testing.T) {
	const runID = "20261221T100800Z-nightly"
	rig := newHCRig(t, runID)
	rig.writeResult("ok")
	job := hcJob()
	job.WorkspaceID = "hc:vs-flow"

	// WorkspaceGet for a virtual space is s3's; until it exists the runner falls
	// back to bermuda's own space, which is also what it does when a named space
	// has gone. Either way the terminal carries a bermuda.space label.
	run, err := rig.runner.Execute(context.Background(), job, runID)
	if err != nil || run.Outcome != OutcomeDone {
		t.Fatalf("Execute = %v / %v", run, err)
	}
	line := rig.fake.CLI("run")[0].Line()
	if strings.Count(line, "bermuda.space=") != 1 {
		t.Errorf("hc run line has %d space labels: %s", strings.Count(line, "bermuda.space="), line)
	}
}
