package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// ---------------------------------------------------------------- test kit

// runTestFast shrinks the wait timings to test scale and puts them back.
func runTestFast(t *testing.T) {
	t.Helper()
	oldPoll, oldChunk, oldSlack := runWaitPoll, runWaitChunk, runWaitSlack
	runWaitPoll, runWaitChunk, runWaitSlack = 5*time.Millisecond, 2*time.Second, 2*time.Second
	t.Cleanup(func() { runWaitPoll, runWaitChunk, runWaitSlack = oldPoll, oldChunk, oldSlack })
}

// runTerm is a terminal as hc reports it. status "" is a terminal that reports
// none (null); state is "live" or "finished".
func runTerm(addr, state string, turn int, status string, labels map[string]string) string {
	m := map[string]any{"address": addr, "state": state, "turn": turn, "cwd": "/work", "labels": labels}
	if labels == nil {
		m["labels"] = map[string]string{}
	}
	if status != "" {
		m["status"] = map[string]string{"app": "claude-code", "state": status}
	} else {
		m["status"] = nil
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// runList is a terminal.list result.
func runList(terms ...string) string {
	return `{"hidden_finished":0,"machines":[],"terminals":[` + strings.Join(terms, ",") + `]}`
}

func runSpec() LaunchSpec {
	return LaunchSpec{
		WorkspaceID: "hc:vs-bermuda", TabLabel: "nightly", CWD: "/work",
		Env:       map[string]string{"BERMUDA_RUN_DIR": "/r", "BERMUDA_JOB_ID": "nightly", "EXTRA": "1"},
		AgentName: "bm-nightly-r1", Kind: "claude", AgentArgs: []string{"--model", "opus", "--add-dir", "/r"},
		RunID: "r1", JobID: "nightly",
	}
}

const runStarted = `{"address":"t17","agent":"env","cwd":"/work","name":"bm-nightly-r1","state":"live","turn":0}`

// kinds lists what the fake was asked, in order: "rpc:<method>" or the first
// word of a CLI call.
func runKinds(f *herdrtest.Fake) []string {
	var out []string
	for _, c := range f.Calls() {
		if c.RPC {
			out = append(out, "rpc:"+c.Method)
		} else if len(c.Args) > 0 {
			out = append(out, c.Args[0])
		}
	}
	return out
}

// ----------------------------------------------------------------- S3.1 launch

// The whole launch is one "hc run --bg": the argument list of S3.1, to the
// letter, with the environment sorted and nothing typed into a shell (S3.4).
func TestLaunchIsOneHeadlessHcRunWithTheSpecArgs(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(runList()))
	fake.OnCLI("run", herdrtest.Out(runStarted))

	got, err := h.Launch(context.Background(), runSpec())
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if got == nil || got.PaneID != "hc:t17" || got.TabID != "hc:t17" {
		t.Fatalf("Launched = %+v, want both ids hc:t17", got)
	}
	runs := fake.CLI("run")
	if len(runs) != 1 {
		t.Fatalf("hc run called %d times, want exactly 1", len(runs))
	}
	want := "run --bg --outlive-parent --no-notify --name bm-nightly-r1 --cwd /work" +
		" --label bermuda.run=r1 --label bermuda.job=nightly --label bermuda.agent=bm-nightly-r1" +
		" --label bermuda.space=hc:vs-bermuda" +
		" -- env BERMUDA_JOB_ID=nightly BERMUDA_RUN_DIR=/r EXTRA=1 claude --model opus --add-dir /r"
	if runs[0].Line() != want {
		t.Errorf("hc was run as\n  %s\nwant\n  %s", runs[0].Line(), want)
	}
	// S3.4: a program is started, a shell is never typed into.
	for _, k := range runKinds(fake) {
		if k != "run" && k != "rpc:terminal.list" {
			t.Errorf("launch also made a %q call; it must be the hc run and the anchor lookup only", k)
		}
	}
}

// The same spec always makes the same command, whatever order the map yields.
func TestLaunchEnvironmentIsSorted(t *testing.T) {
	spec := runSpec()
	spec.Env = map[string]string{"Z": "1", "A": "2", "M": "3", "B": "4", "BERMUDA_RUN_DIR": "/r"}
	first := strings.Join(runLaunchArgs(spec, ""), " ")
	for i := 0; i < 20; i++ {
		if again := strings.Join(runLaunchArgs(spec, ""), " "); again != first {
			t.Fatalf("argument list changed between calls:\n%s\n%s", first, again)
		}
	}
	if !strings.Contains(first, "-- env A=2 B=4 BERMUDA_RUN_DIR=/r M=3 Z=1 claude") {
		t.Errorf("environment not sorted: %s", first)
	}
}

// With nothing to inject there is no env wrapper; the agent's own arguments
// follow the kind after "--", dashes and all, so hc cannot read them as its own.
func TestLaunchWithoutEnvironmentRunsTheAgentDirectly(t *testing.T) {
	spec := runSpec()
	spec.Env = nil
	spec.AgentArgs = []string{"--dangerously-skip-permissions", "-p", "x y"}
	args := runLaunchArgs(spec, "")
	if got := strings.Join(args[len(args)-4:], "|"); got != "claude|--dangerously-skip-permissions|-p|x y" {
		t.Errorf("tail of the argument list = %q", got)
	}
	for i, a := range args {
		if a == "--" {
			if args[i+1] != "claude" {
				t.Errorf("after -- comes %q, want the agent kind", args[i+1])
			}
			return
		}
	}
	t.Error("no -- before the agent")
}

// S3.2a: the workspace label is there when the run has a workspace, and only then.
func TestLaunchLabelsTheWorkspaceOnlyWhenThereIsOne(t *testing.T) {
	spec := runSpec()
	with := strings.Join(runLaunchArgs(spec, ""), " ")
	if !strings.Contains(with, "--label bermuda.space=hc:vs-bermuda") {
		t.Errorf("no space label with a workspace: %s", with)
	}
	spec.WorkspaceID = ""
	if without := strings.Join(runLaunchArgs(spec, ""), " "); strings.Contains(without, "bermuda.space") {
		t.Errorf("space label with no workspace: %s", without)
	}
	spec.WorkspaceID = "   "
	if blank := strings.Join(runLaunchArgs(spec, ""), " "); strings.Contains(blank, "bermuda.space") {
		t.Errorf("space label for a blank workspace id: %s", blank)
	}
}

// S3.3: a live terminal labelled bermuda.anchor=1 is the parent; of several the
// lowest address wins (t3 before t10), and a finished one is not an anchor.
func TestLaunchParentsTheRunToTheLiveAnchor(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(runList(
		runTerm("t10", "live", 0, "", map[string]string{"bermuda.anchor": "1"}),
		runTerm("t2", "finished", 0, "", map[string]string{"bermuda.anchor": "1"}),
		runTerm("t3", "live", 0, "", map[string]string{"bermuda.anchor": "1"}),
	)))
	fake.OnCLI("run", herdrtest.Out(runStarted))

	if _, err := h.Launch(context.Background(), runSpec()); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	line := fake.CLI("run")[0].Line()
	if !strings.Contains(line, " --parent t3 -- env ") {
		t.Errorf("no --parent t3 before the program: %s", line)
	}
	if strings.Count(line, "--parent") != 1 {
		t.Errorf("--parent appears %d times: %s", strings.Count(line, "--parent"), line)
	}
	list := fake.RPC("terminal.list")
	if len(list) != 1 {
		t.Fatalf("anchor looked up %d times, want 1", len(list))
	}
	var labels map[string]string
	if err := list[0].Param("labels", &labels); err != nil || labels["bermuda.anchor"] != "1" || len(labels) != 1 {
		t.Errorf("anchor lookup asked for labels %v (%v), want only bermuda.anchor=1", labels, err)
	}
}

// S3.3: no anchor, no --parent, and the run still starts. A finished-only
// anchor is no anchor.
func TestLaunchWithoutAnchorHasNoParent(t *testing.T) {
	for name, list := range map[string]string{
		"none":          runList(),
		"finished only": runList(runTerm("t2", "finished", 0, "", map[string]string{"bermuda.anchor": "1"})),
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.list", herdrtest.Result(list))
			fake.OnCLI("run", herdrtest.Out(runStarted))
			if _, err := h.Launch(context.Background(), runSpec()); err != nil {
				t.Fatalf("Launch: %v", err)
			}
			if line := fake.CLI("run")[0].Line(); strings.Contains(line, "--parent") {
				t.Errorf("--parent without an anchor: %s", line)
			}
		})
	}
}

// S3.11: not being able to ask about an anchor never fails a run, and nothing
// else is done for visibility (no terminal.keep, no herdr-app call).
func TestLaunchSurvivesAnAnchorLookupThatFails(t *testing.T) {
	h, fake := fastHC(t)
	app := herdrtest.NewHerdrApp(t)
	h.AppBin = app.Bin()
	fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "core busy"))
	fake.OnCLI("run", herdrtest.Out(runStarted))

	got, err := h.Launch(context.Background(), runSpec())
	if err != nil || got == nil {
		t.Fatalf("Launch = %+v, %v: an anchor lookup failure must not fail the run", got, err)
	}
	if line := fake.CLI("run")[0].Line(); strings.Contains(line, "--parent") {
		t.Errorf("--parent after a failed lookup: %s", line)
	}
	for _, k := range runKinds(fake) {
		if k == "rpc:terminal.keep" || k == "keep" {
			t.Errorf("visibility call %q made", k)
		}
	}
	if n := len(app.Calls()); n != 0 {
		t.Errorf("herdr-app was called %d times; visibility is hc run --parent only", n)
	}
}

// S3.2: a live terminal already holding the name is an error. Never a renamed
// launch, never a second try; nothing exists afterwards, so no *Launched.
func TestLaunchNameTakenIsAnErrorAndNeverRenamed(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(runList()))
	fake.OnCLI("run", herdrtest.CLIError("name_taken", `a live terminal is already named "bm-nightly-r1"`))

	got, err := h.Launch(context.Background(), runSpec())
	if err == nil || got != nil {
		t.Fatalf("Launch = %+v, %v, want an error and no Launched", got, err)
	}
	if !strings.HasPrefix(err.Error(), "create tab: ") {
		t.Errorf("error %q is not worded for the run record (create tab: ...)", err)
	}
	if !IsKind(err, "name_taken") || !strings.Contains(err.Error(), "already named") {
		t.Errorf("error %q lost hc's kind or message", err)
	}
	if n := len(fake.CLI("run")); n != 1 {
		t.Errorf("hc run called %d times, want 1: a name clash is not retried or renamed", n)
	}
}

// A launch that cannot be found or closed again is refused before hc is asked.
func TestLaunchRefusesASpecItCouldNotCloseOrFind(t *testing.T) {
	cases := map[string]func(*LaunchSpec){
		"no agent name":      func(s *LaunchSpec) { s.AgentName = "" },
		"blank agent name":   func(s *LaunchSpec) { s.AgentName = "  " },
		"upper case name":    func(s *LaunchSpec) { s.AgentName = "Bm-Nightly" },
		"leading dash":       func(s *LaunchSpec) { s.AgentName = "-bm" },
		"leading underscore": func(s *LaunchSpec) { s.AgentName = "_bm" },
		"leading dot":        func(s *LaunchSpec) { s.AgentName = ".bm" },
		"shaped like t7":     func(s *LaunchSpec) { s.AgentName = "t7" },
		"shaped like t1b":    func(s *LaunchSpec) { s.AgentName = "t1b" },
		"shaped like t7x":    func(s *LaunchSpec) { s.AgentName = "t7x" },
		"name with a colon":  func(s *LaunchSpec) { s.AgentName = "w1R:pD" },
		"name over 32 chars": func(s *LaunchSpec) { s.AgentName = strings.Repeat("a", 33) },
		"no kind":            func(s *LaunchSpec) { s.Kind = "" },
		"no run id (S3.10)":  func(s *LaunchSpec) { s.RunID = "" },
		"blank run id":       func(s *LaunchSpec) { s.RunID = " " },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			h, fake := fastHC(t)
			spec := runSpec()
			mutate(&spec)
			got, err := h.Launch(context.Background(), spec)
			if err == nil || got != nil || !strings.HasPrefix(err.Error(), "create tab: ") {
				t.Fatalf("Launch = %+v, %v, want create tab: error and no Launched", got, err)
			}
			if n := len(fake.Calls()); n != 0 {
				t.Errorf("hc was asked %d things for a spec that cannot work", n)
			}
		})
	}
	// The longest legal name, every legal character, and the names that look
	// like addresses but are not (measured against hc 0.1.23: it accepts these).
	for _, name := range []string{"a-b_c.9" + strings.Repeat("z", 25), "tt", "test", "t", "t-1", "t_1", "9ab", "a", "bm-nightly-r1"} {
		spec := runSpec()
		spec.AgentName = name
		if err := runCheckSpec(spec); err != nil {
			t.Errorf("name %q refused: %v", name, err)
		}
	}
}

// hc run that exits 0 but names no terminal: the run is looked up by name
// rather than left running with nobody holding its address; if that finds
// nothing it is an error with no Launched.
func TestLaunchFallsBackToTheNameWhenHcPrintsNoAddress(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(runList()))
	fake.OnCLI("run", herdrtest.Out("started\n"))
	fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t21", "live", 0, "", nil)))

	got, err := h.Launch(context.Background(), runSpec())
	if err != nil || got == nil || got.TabID != "hc:t21" {
		t.Fatalf("Launch = %+v, %v, want hc:t21 found by name", got, err)
	}
	var param string
	if err := fake.RPC("terminal.get")[0].Param("terminal", &param); err != nil || param != "bm-nightly-r1" {
		t.Errorf("looked up %q (%v), want the agent name", param, err)
	}

	h2, fake2 := fastHC(t)
	fake2.OnRPC("terminal.list", herdrtest.Result(runList()))
	fake2.OnCLI("run", herdrtest.Out(""))
	fake2.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal"))
	got, err = h2.Launch(context.Background(), runSpec())
	if err == nil || got != nil || !strings.HasPrefix(err.Error(), "create tab: ") {
		t.Fatalf("Launch = %+v, %v, want create tab: error and no Launched", got, err)
	}
}

// LaunchSpec.Timeout bounds the whole launch.
func TestLaunchHonoursTheSpecTimeout(t *testing.T) {
	h, fake := fastHC(t)
	h.CallTimeout = 30 * time.Second
	fake.OnRPC("terminal.list", herdrtest.Result(runList()))
	fake.OnCLI("run", herdrtest.Hang())
	spec := runSpec()
	spec.Timeout = 250 * time.Millisecond

	start := time.Now()
	got, err := h.Launch(context.Background(), spec)
	if err == nil || got != nil || !strings.HasPrefix(err.Error(), "create tab: ") {
		t.Fatalf("Launch = %+v, %v", got, err)
	}
	if !IsKind(err, "timeout") {
		t.Errorf("error %q is not a timeout", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %s for a 250ms launch timeout", took)
	}
}

// -------------------------------------------------------------- S3.2 resolving

func runGet(f *herdrtest.Fake) []string {
	var out []string
	for _, c := range f.RPC("terminal.get") {
		var s string
		_ = c.Param("terminal", &s)
		out = append(out, s)
	}
	return out
}

// An "hc:tN" id is an address: one terminal.get with the prefix stripped, and
// no search by label.
func TestResolveAnHCIDIsOneGetWithoutTheLabelSearch(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 2, "idle", map[string]string{"bermuda.agent": "bm-a"})))

	a, err := h.AgentGet(context.Background(), "hc:t7")
	if err != nil || a.PaneID != "hc:t7" {
		t.Fatalf("AgentGet = %+v, %v", a, err)
	}
	if got := runGet(fake); len(got) != 1 || got[0] != "t7" {
		t.Errorf("terminal.get asked for %v, want [t7]", got)
	}
	if n := len(fake.RPC("terminal.list")); n != 0 {
		t.Errorf("an id was searched by label (%d list calls)", n)
	}
}

// A name is looked for by label on a live terminal first.
func TestResolveANameFindsTheLiveTerminalByLabel(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(runList(
		runTerm("t4", "finished", 1, "", map[string]string{"bermuda.agent": "bm-a"}),
		runTerm("t9", "live", 1, "working", map[string]string{"bermuda.agent": "bm-a", "bermuda.space": "vs-x"}),
	)))
	a, err := h.AgentGet(context.Background(), "bm-a")
	if err != nil {
		t.Fatalf("AgentGet: %v", err)
	}
	if a.PaneID != "hc:t9" || a.TabID != "hc:t9" || a.AgentStatus != herdrcli.StatusWorking || a.Name != "bm-a" {
		t.Errorf("agent = %+v, want the live terminal t9", a)
	}
	if a.WorkspaceID != "hc:vs-x" {
		t.Errorf("WorkspaceID = %q, want the space label with the hc: prefix", a.WorkspaceID)
	}
	var labels map[string]string
	if err := fake.RPC("terminal.list")[0].Param("labels", &labels); err != nil || labels["bermuda.agent"] != "bm-a" {
		t.Errorf("searched labels %v (%v), want bermuda.agent=bm-a", labels, err)
	}
	if n := len(fake.RPC("terminal.get")); n != 0 {
		t.Errorf("terminal.get called %d times though the label matched", n)
	}
}

// No label match: the terminal hc itself calls that, live or finished.
func TestResolveANameFallsBackToTheHcName(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(runList()))
	fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t5", "live", 0, "idle", nil)))

	a, err := h.AgentGet(context.Background(), "helper")
	if err != nil || a.PaneID != "hc:t5" {
		t.Fatalf("AgentGet = %+v, %v", a, err)
	}
	if got := runGet(fake); len(got) != 1 || got[0] != "helper" {
		t.Errorf("terminal.get asked for %v, want [helper]", got)
	}
	if kinds := runKinds(fake); kinds[0] != "rpc:terminal.list" || kinds[1] != "rpc:terminal.get" {
		t.Errorf("order %v, want the label search before the name lookup", kinds)
	}
}

// Only "hc:" makes an address. A bare "t7" is not a name hc would give a
// terminal, but hc's own lookup reads it as the address: it goes label-then-get
// like any other target and is still found.
func TestResolveABareAddressLooksLikeANameSoItGoesTheNameWay(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(runList()))
	fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)))
	if _, err := h.AgentGet(context.Background(), "t7"); err != nil {
		t.Fatalf("AgentGet: %v", err)
	}
	if kinds := runKinds(fake); len(kinds) != 2 || kinds[0] != "rpc:terminal.list" {
		t.Errorf("calls %v, want the label search first", kinds)
	}
}

// A terminal that does not exist is the "gone" class reconcile reads as gone,
// whether it was asked for by id or by name, and so is a target that cannot be
// ours (a TUI pane id), which costs hc nothing.
func TestResolveGoneIsTheGoneClass(t *testing.T) {
	isGone := func(err error) bool { return herdrcli.Code(err, CodeAgentGone) }

	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal"))
	fake.OnRPC("terminal.list", herdrtest.Result(runList()))
	for _, target := range []string{"hc:t99", "bm-missing"} {
		if _, err := h.AgentGet(context.Background(), target); !isGone(err) {
			t.Errorf("AgentGet(%q) = %v, want the gone class", target, err)
		}
	}

	h2, fake2 := fastHC(t)
	for _, target := range []string{"w1R:pD", "w1:pd", "a:b", "", "  ", "UPPER", strings.Repeat("a", 40), "has space"} {
		if _, err := h2.AgentGet(context.Background(), target); !isGone(err) {
			t.Errorf("AgentGet(%q) = %v, want the gone class", target, err)
		}
	}
	if n := len(fake2.Calls()); n != 0 {
		t.Errorf("hc was asked %d times about targets that cannot be hc terminals", n)
	}
}

// Failure to ask is not "gone": a core that did not answer must not read as a
// terminal that is not there.
func TestResolveFailureToAskIsNotGone(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.RPCError("unavailable", "core busy"))
	fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "core busy"))
	for _, target := range []string{"hc:t7", "bm-a"} {
		_, err := h.AgentGet(context.Background(), target)
		if err == nil || herdrcli.Code(err, CodeAgentGone) || !IsKind(err, "unavailable") {
			t.Errorf("AgentGet(%q) = %v, want the unavailable error unchanged", target, err)
		}
	}
}

// ----------------------------------------------------------------- S3.6 state

func TestAgentGetMapsStatusState(t *testing.T) {
	for _, tc := range []struct {
		name, state, status string
		want                herdrcli.AgentStatus
	}{
		{"idle", "live", "idle", herdrcli.StatusIdle},
		{"working", "live", "working", herdrcli.StatusWorking},
		{"blocked", "live", "blocked", herdrcli.StatusBlocked},
		{"done", "live", "done", herdrcli.StatusDone},
		{"no status reported", "live", "", herdrcli.StatusUnknown},
		{"error: the turn is over and the agent is at rest (R17)", "live", "error", herdrcli.StatusIdle},
		{"a word nobody knows", "live", "pondering", herdrcli.StatusUnknown},
		// A finished terminal is done, not an error and not unknown: that is what
		// ends the runner's watch for a result file.
		{"finished", "finished", "", herdrcli.StatusDone},
		{"finished though its last word was working", "finished", "working", herdrcli.StatusDone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", tc.state, 3, tc.status, nil)))
			a, err := h.AgentGet(context.Background(), "hc:t7")
			if err != nil {
				t.Fatalf("AgentGet: %v", err)
			}
			if a.AgentStatus != tc.want {
				t.Errorf("status = %q, want %q", a.AgentStatus, tc.want)
			}
		})
	}
}

// The ids a reused persistent agent is recorded under, and the name fields.
func TestAgentGetFillsTheFieldsAReusedAgentIsRecordedUnder(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 3, "idle", nil)))
	a, err := h.AgentGet(context.Background(), "hc:t7")
	if err != nil {
		t.Fatal(err)
	}
	if a.PaneID != "hc:t7" || a.TabID != "hc:t7" || a.CWD != "/work" || a.Agent != "claude-code" || !a.InteractiveReady {
		t.Errorf("agent = %+v", a)
	}
	if a.WorkspaceID != "" {
		t.Errorf("WorkspaceID = %q with no space label", a.WorkspaceID)
	}
	// The name is the bermuda agent label, else hc's own name.
	got := runAgentOf(Terminal{Address: "t1", Name: "hcname", State: "live"})
	if got.Name != "hcname" {
		t.Errorf("Name = %q, want the hc name", got.Name)
	}
	got = runAgentOf(Terminal{Address: "t1", Name: "hcname", State: "live", Labels: map[string]string{LabelAgent: "bm-x"}})
	if got.Name != "bm-x" {
		t.Errorf("Name = %q, want the bermuda agent label first", got.Name)
	}
}

// -------------------------------------------------------------- S3.8 read

func TestAgentReadIsHcReadText(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnCLI("read", herdrtest.Out("line one\nline two\n"))

	got, err := h.AgentRead(context.Background(), "hc:t7")
	if err != nil || got != "line one\nline two\n" {
		t.Fatalf("AgentRead = %q, %v", got, err)
	}
	if calls := fake.CLI("read"); len(calls) != 1 || calls[0].Line() != "read t7" {
		t.Errorf("hc was run as %v, want exactly: read t7", calls)
	}
	if n := len(fake.RPC("terminal.list")); n != 0 {
		t.Errorf("an id was searched by label")
	}
}

func TestAgentReadResolvesAName(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(runList(runTerm("t9", "live", 1, "idle", map[string]string{"bermuda.agent": "bm-a"}))))
	fake.OnCLI("read", herdrtest.Out("screen"))
	got, err := h.AgentRead(context.Background(), "bm-a")
	if err != nil || got != "screen" {
		t.Fatalf("AgentRead = %q, %v", got, err)
	}
	if line := fake.CLI("read")[0].Line(); line != "read t9" {
		t.Errorf("hc was run as %q, want the resolved address", line)
	}
}

func TestAgentReadOfAGoneTerminalIsTheGoneClass(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnCLI("read", herdrtest.CLIError("not_found", "no terminal"))
	if _, err := h.AgentRead(context.Background(), "hc:t7"); !herdrcli.Code(err, CodeAgentGone) {
		t.Errorf("err = %v, want the gone class", err)
	}
	if _, err := h.AgentRead(context.Background(), "w1R:pD"); !herdrcli.Code(err, CodeAgentGone) {
		t.Errorf("err = %v, want the gone class for a TUI id", err)
	}
	fake.OnCLI("read", herdrtest.CLIError("unavailable", "busy"))
	if _, err := h.AgentRead(context.Background(), "hc:t7"); err == nil || herdrcli.Code(err, CodeAgentGone) {
		t.Errorf("err = %v, want the unavailable error, not gone", err)
	}
}

// ----------------------------------------------------------- S3.9 metadata

func runLabelCalls(t *testing.T, f *herdrtest.Fake) (terminals []string, labels []map[string]string) {
	t.Helper()
	for _, c := range f.RPC("terminal.label") {
		var term string
		var l map[string]string
		if err := c.Param("terminal", &term); err != nil {
			t.Fatal(err)
		}
		if err := c.Param("labels", &l); err != nil {
			t.Fatal(err)
		}
		terminals, labels = append(terminals, term), append(labels, l)
	}
	return
}

func TestReportPaneMetadataSetsTitleAndStateLabels(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.label", herdrtest.Result(runTerm("t7", "live", 0, "", nil)))

	err := h.ReportPaneMetadata(context.Background(), "hc:t7", "bermuda", herdrcli.PaneMetadata{
		DisplayAgent: "bermuda:nightly", Title: "nightly",
		Tokens: map[string]string{"bermuda_job": "nightly", "bermuda_run": "r1", "bermuda_phase": "parked: no_result"},
	})
	if err != nil {
		t.Fatalf("ReportPaneMetadata: %v", err)
	}
	terms, labels := runLabelCalls(t, fake)
	if len(terms) != 1 || terms[0] != "t7" {
		t.Fatalf("labelled %v, want [t7]", terms)
	}
	want := map[string]string{"bermuda.title": "nightly", "bermuda.state": "parked: no_result"}
	if len(labels[0]) != 2 || labels[0]["bermuda.title"] != want["bermuda.title"] || labels[0]["bermuda.state"] != want["bermuda.state"] {
		t.Errorf("labels = %v, want exactly %v", labels[0], want)
	}
	if n := len(fake.RPC("terminal.list")) + len(fake.RPC("terminal.get")); n != 0 {
		t.Errorf("an hc: id cost %d lookups", n)
	}
}

// An empty value would remove the label rather than set it, so it is not sent.
func TestReportPaneMetadataSkipsEmptyValues(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.label", herdrtest.Result(runTerm("t7", "live", 0, "", nil)))
	ctx := context.Background()

	if err := h.ReportPaneMetadata(ctx, "hc:t7", "bermuda", herdrcli.PaneMetadata{Title: "nightly"}); err != nil {
		t.Fatal(err)
	}
	if err := h.ReportPaneMetadata(ctx, "hc:t7", "bermuda", herdrcli.PaneMetadata{Tokens: map[string]string{"bermuda_phase": "running"}}); err != nil {
		t.Fatal(err)
	}
	_, labels := runLabelCalls(t, fake)
	if len(labels) != 2 || len(labels[0]) != 1 || labels[0]["bermuda.title"] != "nightly" || len(labels[1]) != 1 || labels[1]["bermuda.state"] != "running" {
		t.Fatalf("labels sent = %v", labels)
	}

	before := len(fake.Calls())
	if err := h.ReportPaneMetadata(ctx, "hc:t7", "bermuda", herdrcli.PaneMetadata{DisplayAgent: "x", Tokens: map[string]string{"bermuda_phase": "", "bermuda_job": "j"}}); err != nil {
		t.Fatal(err)
	}
	if after := len(fake.Calls()); after != before {
		t.Errorf("a call with nothing to say reached hc (%d new calls)", after-before)
	}
}

func TestReportPaneMetadataResolvesANameAndRefusesAForeignID(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(runList(runTerm("t9", "live", 1, "idle", map[string]string{"bermuda.agent": "bm-a"}))))
	fake.OnRPC("terminal.label", herdrtest.Result(runTerm("t9", "live", 0, "", nil)))
	if err := h.ReportPaneMetadata(context.Background(), "bm-a", "bermuda", herdrcli.PaneMetadata{Title: "j"}); err != nil {
		t.Fatalf("by name: %v", err)
	}
	if terms, _ := runLabelCalls(t, fake); len(terms) != 1 || terms[0] != "t9" {
		t.Errorf("labelled %v, want [t9]", terms)
	}

	before := len(fake.Calls())
	err := h.ReportPaneMetadata(context.Background(), "w1R:pD", "bermuda", herdrcli.PaneMetadata{Title: "j"})
	if err == nil {
		t.Error("a TUI pane id was accepted")
	}
	if after := len(fake.Calls()); after != before {
		t.Errorf("a TUI pane id reached hc (%d new calls)", after-before)
	}

	// A failure is returned, for the runner to keep as MetaErr.
	fake.OnRPC("terminal.label", herdrtest.RPCError("not_found", "no terminal"))
	if err := h.ReportPaneMetadata(context.Background(), "hc:t7", "bermuda", herdrcli.PaneMetadata{Title: "j"}); !IsNotFound(err) {
		t.Errorf("err = %v, want hc's not_found passed on", err)
	}
}

// -------------------------------------------------------------- S3.10 close

func TestTabCloseKillsThenRemovesATerminalBermudaStarted(t *testing.T) {
	for name, labels := range map[string]map[string]string{
		"a run":                    {"bermuda.run": "r1"},
		"an owned non-run (S4.1a)": {"bermuda.owned": "1", "bermuda.space": "hc:vs-x"},
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 1, "idle", labels)))
			fake.OnCLI("kill", herdrtest.Out(runTerm("t7", "finished", 1, "", labels)))
			fake.OnCLI("rm", herdrtest.Out(`{"removed":"t7"}`))

			if err := h.TabClose(context.Background(), "hc:t7"); err != nil {
				t.Fatalf("TabClose: %v", err)
			}
			var cli []string
			for _, c := range fake.Calls() {
				if !c.RPC {
					cli = append(cli, c.Line())
				}
			}
			if strings.Join(cli, "|") != "kill t7|rm t7" {
				t.Errorf("hc was run as %v, want kill t7 then rm t7", cli)
			}
		})
	}
}

// Never kill a terminal bermuda did not start.
func TestTabCloseLeavesAForeignTerminalAlone(t *testing.T) {
	for name, labels := range map[string]map[string]string{
		"no labels":                   nil,
		"someone else's labels":       {"herdr.space": "s1", "bermuda.name": "ada"},
		"the board's own terminal":    {"bermuda.board": "1", "bermuda.anchor": "1"},
		"owned set to something else": {"bermuda.owned": "0"},
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 1, "idle", labels)))
			err := h.TabClose(context.Background(), "hc:t7")
			if !errors.Is(err, ErrNotOwned) {
				t.Fatalf("TabClose = %v, want ErrNotOwned", err)
			}
			if len(fake.CLI("kill"))+len(fake.CLI("rm")) != 0 {
				t.Error("a terminal bermuda did not start was killed or removed")
			}
		})
	}
}

// One that is already gone is closed; one that already finished is only removed.
func TestTabCloseIsRepeatable(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal"))
	if err := h.TabClose(context.Background(), "hc:t7"); err != nil {
		t.Errorf("a terminal that is gone: %v", err)
	}
	if len(fake.CLI("kill"))+len(fake.CLI("rm")) != 0 {
		t.Error("hc was told to kill something that is not there")
	}

	h2, fake2 := fastHC(t)
	fake2.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "finished", 1, "", map[string]string{"bermuda.run": "r1"})))
	fake2.OnCLI("rm", herdrtest.Out(`{"removed":"t7"}`))
	if err := h2.TabClose(context.Background(), "hc:t7"); err != nil {
		t.Fatalf("a finished terminal: %v", err)
	}
	if len(fake2.CLI("kill")) != 0 || len(fake2.CLI("rm")) != 1 {
		t.Errorf("finished terminal: kill %d, rm %d, want 0 and 1", len(fake2.CLI("kill")), len(fake2.CLI("rm")))
	}
}

// An id that is not this backend's is refused without asking hc: asked, it
// would read as "no such terminal" and so as closed, when nothing was.
func TestTabCloseRefusesIDsOfTheOtherBackend(t *testing.T) {
	h, fake := fastHC(t)
	for _, id := range []string{"w1R:t7", "w1R", "t7", "", "  ", "hc:", "bm-a"} {
		if err := h.TabClose(context.Background(), id); err == nil {
			t.Errorf("TabClose(%q) = nil, want an error", id)
		}
	}
	if n := len(fake.Calls()); n != 0 {
		t.Errorf("hc was asked %d times about ids that are not its own", n)
	}
}

// --------------------------------------------------------------- S3.5 prompt

// The turn T is read before the send, the send follows S2.7, and the answer is
// the status once the turn is past T and the agent is idle again.
func TestAgentPromptWaitsForTheTurnToAdvanceAndSettle(t *testing.T) {
	runTestFast(t)
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)),    // resolve: T = 0
		herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)),    // typed, not started: idle at turn 0 is not settled
		herdrtest.Result(runTerm("t7", "live", 1, "working", nil)), // working
		herdrtest.Result(runTerm("t7", "live", 1, "idle", nil)),    // turn 1, idle: settled
	)...)
	fake.OnCLI("send", herdrtest.Out(`{"started":true,"status":"working","turn":1}`))
	fake.OnCLI("wait", herdrtest.Out(`{"ended":false,"reason":"timeout","status":null,"terminal":"t7","turn":0,"children":[]}`))

	status, err := h.AgentPrompt(context.Background(), "hc:t7", "Read the file /r/prompt.md", 30*time.Second)
	if err != nil || status != herdrcli.StatusIdle {
		t.Fatalf("AgentPrompt = %q, %v, want idle", status, err)
	}
	want := "rpc:terminal.get,send,rpc:terminal.get,wait,rpc:terminal.get,wait,rpc:terminal.get"
	if got := strings.Join(runKinds(fake), ","); got != want {
		t.Errorf("calls\n  %s\nwant\n  %s", got, want)
	}
	send := fake.CLI("send")[0]
	if send.Line() != "send t7 -- Read the file /r/prompt.md" {
		t.Errorf("send was %q", send.Line())
	}
	w := fake.CLI("wait")[0]
	if !strings.HasPrefix(w.Line(), "wait t7 --json --timeout ") {
		t.Errorf("wait was %q, want an explicit --timeout", w.Line())
	}
}

// S3.5 / section 0: a launch task is settled only at turn >= 1. hc wait says
// idle at turn 0 straight after launch, before the agent has begun.
func TestAgentPromptIdleAtTurnZeroIsNotSettled(t *testing.T) {
	runTestFast(t)
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)))
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	fake.OnCLI("wait", herdrtest.Out(`{"ended":false,"reason":"timeout","turn":0,"children":[]}`))

	start := time.Now()
	status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 250*time.Millisecond)
	if !herdrcli.Code(err, "timeout") {
		t.Fatalf("err = %v, want the timeout class: idle at turn 0 must not count as done", err)
	}
	if status != herdrcli.StatusIdle {
		t.Errorf("status = %q, want the last one seen (idle)", status)
	}
	if took := time.Since(start); took < 200*time.Millisecond || took > 5*time.Second {
		t.Errorf("returned after %s for a 250ms deadline", took)
	}
}

// T is the turn before the send, not 0: a reused agent already at turn 5 is
// settled at turn 6, not at once.
func TestAgentPromptSettlesOnlyPastTheTurnItStartedAt(t *testing.T) {
	runTestFast(t)
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(runTerm("t7", "live", 5, "idle", nil)), // resolve: T = 5
		herdrtest.Result(runTerm("t7", "live", 5, "idle", nil)), // still turn 5
		herdrtest.Result(runTerm("t7", "live", 6, "blocked", nil)),
	)...)
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	fake.OnCLI("wait", herdrtest.Out(`{"ended":false,"reason":"timeout","turn":5,"children":[]}`))

	status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 10*time.Second)
	if err != nil || status != herdrcli.StatusBlocked {
		t.Fatalf("AgentPrompt = %q, %v, want blocked once past turn 5", status, err)
	}
	if n := len(fake.RPC("terminal.get")); n != 3 {
		t.Errorf("terminal.get called %d times, want 3 (it returned at turn 5)", n)
	}
}

// idle, done, blocked and error end a turn; working, a missing status and a word
// nobody knows do not.
func TestAgentPromptSettledStatuses(t *testing.T) {
	runTestFast(t)
	for _, tc := range []struct {
		status  string
		settles bool
		want    herdrcli.AgentStatus
	}{
		{"idle", true, herdrcli.StatusIdle},
		{"done", true, herdrcli.StatusDone},
		{"blocked", true, herdrcli.StatusBlocked},
		{"working", false, herdrcli.StatusWorking},
		{"", false, herdrcli.StatusUnknown},
		{"error", true, herdrcli.StatusIdle}, // R17
		{"pondering", false, herdrcli.StatusUnknown},
	} {
		t.Run(tc.status+"_"+fmt.Sprint(tc.settles), func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.get", herdrtest.Replies(
				herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)),
				herdrtest.Result(runTerm("t7", "live", 1, tc.status, nil)),
			)...)
			fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
			fake.OnCLI("wait", herdrtest.Out(`{"ended":false,"reason":"timeout","turn":1,"children":[]}`))
			status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 200*time.Millisecond)
			if tc.settles {
				if err != nil || status != tc.want {
					t.Errorf("AgentPrompt = %q, %v, want %q and no error", status, err, tc.want)
				}
				return
			}
			if !herdrcli.Code(err, "timeout") || status != tc.want {
				t.Errorf("AgentPrompt = %q, %v, want the timeout class with last status %q", status, err, tc.want)
			}
		})
	}
}

// A terminal that has ended settles whatever its turn: nothing more can happen.
func TestAgentPromptOnATerminalThatEndedIsDone(t *testing.T) {
	runTestFast(t)
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(runTerm("t7", "live", 2, "working", nil)),
		herdrtest.Result(runTerm("t7", "finished", 2, "", nil)),
	)...)
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 10*time.Second)
	if err != nil || status != herdrcli.StatusDone {
		t.Fatalf("AgentPrompt = %q, %v, want done with no error (turn 2 is not past 2)", status, err)
	}
}

// The deadline carries the last status seen: the runner reads blocked before
// timeout, so a blocked agent is parked as blocked and not as slow.
func TestAgentPromptTimeoutCarriesTheLastStatus(t *testing.T) {
	runTestFast(t)
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(runTerm("t7", "live", 1, "working", nil)),
		herdrtest.Result(runTerm("t7", "live", 1, "working", nil)),
		herdrtest.Result(runTerm("t7", "live", 1, "blocked", nil)),
	)...)
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	fake.OnCLI("wait", herdrtest.Out(`{"ended":false,"reason":"timeout","turn":1,"children":[]}`))
	status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 150*time.Millisecond)
	if !herdrcli.Code(err, "timeout") || status != herdrcli.StatusBlocked {
		t.Fatalf("AgentPrompt = %q, %v, want blocked with the timeout class", status, err)
	}
}

// Nothing could be typed: the S2.7 retries ran out on "unavailable". That, and
// only that, is agent_prompt_stalled, which the runner answers by resending.
func TestAgentPromptUnavailableExhaustedIsStalled(t *testing.T) {
	runTestFast(t)
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)))
	fake.OnCLI("send", herdrtest.CLIError("unavailable", "t7 is still starting: its output has not settled"))

	status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 10*time.Second)
	if !herdrcli.Code(err, "agent_prompt_stalled") || herdrcli.Code(err, "timeout") {
		t.Fatalf("err = %v, want agent_prompt_stalled", err)
	}
	if status != herdrcli.StatusUnknown {
		t.Errorf("status = %q, want unknown", status)
	}
	if n := len(fake.CLI("send")); n < 3 {
		t.Errorf("send tried %d times, want the S2.7 retries", n)
	}
	if n := len(fake.CLI("wait")); n != 0 {
		t.Errorf("waited %d times for a prompt that was never typed", n)
	}
}

// Retries that end in a send going through are not a stall.
func TestAgentPromptSendRecoversAfterRefusals(t *testing.T) {
	runTestFast(t)
	h, fake := fastHC(t)
	h.SendRetryFor, h.SendTotal = 5*time.Second, 10*time.Second
	fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)),
		herdrtest.Result(runTerm("t7", "live", 1, "idle", nil)),
	)...)
	fake.OnCLI("send", herdrtest.Replies(
		herdrtest.Repeat(herdrtest.CLIError("unavailable", "still starting"), 2),
		herdrtest.Out(`{"started":true}`))...)
	status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 10*time.Second)
	if err != nil || status != herdrcli.StatusIdle {
		t.Fatalf("AgentPrompt = %q, %v", status, err)
	}
	if n := len(fake.CLI("send")); n != 3 {
		t.Errorf("send attempted %d times, want 3", n)
	}
}

// Any other failure to type, and a send cancelled while it waited, are passed
// on as they are. Only the unavailable refusal is a stall.
func TestAgentPromptOtherSendFailuresAreNotStalls(t *testing.T) {
	runTestFast(t)
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)))
	fake.OnCLI("send", herdrtest.CLIError("finished", "t7 has finished"))
	_, err := h.AgentPrompt(context.Background(), "hc:t7", "go", time.Second)
	if err == nil || herdrcli.Code(err, "agent_prompt_stalled") || !IsKind(err, "finished") {
		t.Errorf("a finished terminal: err = %v, want hc's finished error unchanged", err)
	}
	if n := len(fake.CLI("send")); n != 1 {
		t.Errorf("a finished terminal was retried (%d sends)", n)
	}

	h2, fake2 := fastHC(t)
	h2.SendRetryEvery, h2.SendRetryFor, h2.SendTotal = 2*time.Second, time.Minute, time.Minute
	fake2.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)))
	fake2.OnCLI("send", herdrtest.CLIError("unavailable", "still starting"))
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(200 * time.Millisecond); cancel() }()
	_, err = h2.AgentPrompt(ctx, "hc:t7", "go", time.Minute)
	if err == nil || herdrcli.Code(err, "agent_prompt_stalled") || !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: err = %v, want the cancellation, not a stall", err)
	}
}

// A terminal that disappears under the wait is the gone class.
func TestAgentPromptTerminalVanishesWhileWaiting(t *testing.T) {
	runTestFast(t)
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)),
		herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)),
		herdrtest.RPCError("not_found", "no terminal"),
	)...)
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	fake.OnCLI("wait", herdrtest.Out(`{"ended":false,"reason":"timeout","turn":0,"children":[]}`))
	status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 10*time.Second)
	if !herdrcli.Code(err, CodeAgentGone) || status != herdrcli.StatusUnknown {
		t.Errorf("AgentPrompt = %q, %v, want unknown and the gone class", status, err)
	}

	// hc wait itself saying not_found is the same.
	h2, fake2 := fastHC(t)
	fake2.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)))
	fake2.OnCLI("send", herdrtest.Out(`{"started":true}`))
	fake2.OnCLI("wait", herdrtest.CLIError("not_found", "no terminal"))
	if _, err := h2.AgentPrompt(context.Background(), "hc:t7", "go", 10*time.Second); !herdrcli.Code(err, CodeAgentGone) {
		t.Errorf("wait not_found: err = %v, want the gone class", err)
	}
}

// A prompt to a target that does not exist is the gone class, and nothing is typed.
func TestAgentPromptToAMissingTargetTypesNothing(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal"))
	_, err := h.AgentPrompt(context.Background(), "hc:t7", "go", time.Second)
	if !herdrcli.Code(err, CodeAgentGone) {
		t.Errorf("err = %v, want the gone class", err)
	}
	if n := len(fake.CLI("send")); n != 0 {
		t.Errorf("sent %d times to a terminal that is not there", n)
	}
}

// Timeout 0 is no deadline of its own: only ctx ends the wait.
func TestAgentPromptWithNoTimeoutIsBoundedByTheContextOnly(t *testing.T) {
	runTestFast(t)
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 1, "working", nil)))
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	fake.OnCLI("wait", herdrtest.Out(`{"ended":false,"reason":"timeout","turn":1,"children":[]}`))
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	_, err := h.AgentPrompt(ctx, "hc:t7", "go", 0)
	if err == nil || herdrcli.Code(err, "timeout") {
		t.Fatalf("err = %v, want the context's error and not the timeout class", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want it to wrap the context deadline", err)
	}
}

// hc wait answers at once for a terminal that is already idle, which is what an
// agent at turn 0 is. Without a floor between looks that is a loop of process
// starts; with one it is a few per second.
func TestAgentPromptDoesNotSpinOnAnImmediateWait(t *testing.T) {
	runTestFast(t)
	runWaitPoll = 60 * time.Millisecond
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)))
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	fake.OnCLI("wait", herdrtest.Out(`{"ended":false,"reason":"timeout","turn":0,"children":[]}`))
	_, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 400*time.Millisecond)
	if !herdrcli.Code(err, "timeout") {
		t.Fatalf("err = %v", err)
	}
	if n := len(fake.CLI("wait")); n > 8 {
		t.Errorf("hc wait ran %d times in 400ms with a 60ms floor", n)
	}
	if n := len(fake.CLI("wait")); n < 2 {
		t.Errorf("hc wait ran %d times: the loop did not look again", n)
	}
}

// hc wait is asked for whole seconds: the chunk, never more than what is left,
// and never less than 1. (A check-in exits 0 and decides nothing, so the loop
// goes back to the terminal; a non-zero exit is no more than that.)
func TestRunSettleAsksHcWaitForAWholeSecondChunk(t *testing.T) {
	for _, tc := range []struct {
		chunk time.Duration
		want  int
	}{
		{60 * time.Second, 60}, {1500 * time.Millisecond, 2}, {200 * time.Millisecond, 1}, {time.Second, 1}, {0, 1},
	} {
		if got := runCeilSeconds(tc.chunk); got != tc.want {
			t.Errorf("runCeilSeconds(%s) = %d, want %d", tc.chunk, got, tc.want)
		}
	}

	runTestFast(t)
	runWaitChunk = 1500 * time.Millisecond
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(runTerm("t7", "live", 1, "working", nil)), // resolve
		herdrtest.Result(runTerm("t7", "live", 1, "working", nil)), // first look: wait
		herdrtest.Result(runTerm("t7", "live", 1, "idle", nil)),
	)...)
	fake.OnCLI("wait", herdrtest.Out("{}"))
	if err := h.AgentWait(context.Background(), "hc:t7", 90*time.Second); err != nil {
		t.Fatalf("AgentWait: %v", err)
	}
	if line := fake.CLI("wait")[0].Line(); line != "wait t7 --json --timeout 2" {
		t.Errorf("wait was %q, want a 1.5s chunk as --timeout 2", line)
	}
}

// A non-zero exit from hc wait (a program's own exit code, a check-in) is not a
// reason to give up: the terminal is read again.
func TestRunSettleToleratesAFailingHcWait(t *testing.T) {
	runTestFast(t)
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(runTerm("t7", "live", 1, "working", nil)), // resolve
		herdrtest.Result(runTerm("t7", "live", 1, "working", nil)), // first look: wait
		herdrtest.Result(runTerm("t7", "live", 1, "idle", nil)),
	)...)
	fake.OnCLI("wait", herdrtest.Fail(124, "[hc] still running as t7"))
	if err := h.AgentWait(context.Background(), "hc:t7", 10*time.Second); err != nil {
		t.Fatalf("AgentWait: %v", err)
	}
}

// ----------------------------------------------------------------- S3.7 wait

func TestAgentWaitDefaultsToTheSettledSet(t *testing.T) {
	runTestFast(t)
	for _, status := range []string{"idle", "done", "blocked"} {
		h, fake := fastHC(t)
		fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 0, status, nil)))
		if err := h.AgentWait(context.Background(), "hc:t7", time.Second); err != nil {
			t.Errorf("%s: %v", status, err)
		}
		if n := len(fake.CLI("wait")); n != 0 {
			t.Errorf("%s: already settled, yet hc wait ran %d times", status, n)
		}
	}
}

func TestAgentWaitHonoursTheStatusSetAndTheTimeout(t *testing.T) {
	runTestFast(t)
	// until working: an idle agent is not there yet, a working one is.
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)),
		herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)),
		herdrtest.Result(runTerm("t7", "live", 1, "working", nil)),
	)...)
	fake.OnCLI("wait", herdrtest.Out("{}"))
	if err := h.AgentWait(context.Background(), "hc:t7", 10*time.Second, herdrcli.StatusWorking); err != nil {
		t.Fatalf("until working: %v", err)
	}
	if n := len(fake.RPC("terminal.get")); n != 3 {
		t.Errorf("terminal.get called %d times, want 3", n)
	}

	// until blocked, while the agent only ever idles: a timeout, and the class.
	h2, fake2 := fastHC(t)
	fake2.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 1, "idle", nil)))
	fake2.OnCLI("wait", herdrtest.Out("{}"))
	start := time.Now()
	err := h2.AgentWait(context.Background(), "hc:t7", 200*time.Millisecond, herdrcli.StatusBlocked)
	if !herdrcli.Code(err, "timeout") {
		t.Fatalf("err = %v, want the timeout class", err)
	}
	if took := time.Since(start); took < 150*time.Millisecond || took > 5*time.Second {
		t.Errorf("returned after %s for a 200ms deadline", took)
	}
	// Several wanted statuses: any one will do.
	h3, fake3 := fastHC(t)
	fake3.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 1, "blocked", nil)))
	if err := h3.AgentWait(context.Background(), "hc:t7", time.Second, herdrcli.StatusIdle, herdrcli.StatusBlocked); err != nil {
		t.Errorf("idle or blocked: %v", err)
	}
}

func TestAgentWaitOnATerminalThatEnded(t *testing.T) {
	runTestFast(t)
	finished := herdrtest.Result(runTerm("t7", "finished", 3, "", nil))

	// done is what a finished terminal is: waiting for it, or for the default
	// settled set, succeeds.
	for _, until := range [][]herdrcli.AgentStatus{nil, {herdrcli.StatusDone}, {herdrcli.StatusIdle, herdrcli.StatusDone}} {
		h, fake := fastHC(t)
		fake.OnRPC("terminal.get", finished)
		if err := h.AgentWait(context.Background(), "hc:t7", time.Second, until...); err != nil {
			t.Errorf("until %v: %v", until, err)
		}
	}
	// Waiting for something it can no longer become is an error at once, not a
	// wait for the deadline, and not the timeout class.
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", finished)
	start := time.Now()
	err := h.AgentWait(context.Background(), "hc:t7", 30*time.Second, herdrcli.StatusWorking)
	if err == nil || herdrcli.Code(err, "timeout") || herdrcli.Code(err, CodeAgentGone) {
		t.Fatalf("err = %v, want a plain error that it has finished", err)
	}
	if !strings.Contains(err.Error(), "finished") || time.Since(start) > 5*time.Second {
		t.Errorf("err = %v after %s", err, time.Since(start))
	}
	if n := len(fake.CLI("wait")); n != 0 {
		t.Errorf("hc wait ran %d times on a finished terminal", n)
	}
}

func TestAgentWaitMissingTargetIsGone(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal"))
	if err := h.AgentWait(context.Background(), "hc:t7", time.Second); !herdrcli.Code(err, CodeAgentGone) {
		t.Errorf("err = %v, want the gone class", err)
	}
}

// ------------------------------------------------------ S3.2b bermuda's space

func runSetParams(t *testing.T, f *herdrtest.Fake) (value string, version int64) {
	t.Helper()
	sets := f.RPC("doc.set")
	if len(sets) == 0 {
		t.Fatal("doc.set was not called")
	}
	last := sets[len(sets)-1]
	var raw json.RawMessage
	if err := last.Param("value", &raw); err != nil {
		t.Fatal(err)
	}
	if err := last.Param("version", &version); err != nil {
		t.Fatal(err)
	}
	return string(raw), version
}

func TestRunEnsureSpaceCreatesTheEntryInAnEmptyDocument(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":null,"version":0}`))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":1}`))

	ws, err := h.RunEnsureSpace(context.Background(), RunBermudaSpaceID, "Bermuda", "/work")
	if err != nil {
		t.Fatalf("RunEnsureSpace: %v", err)
	}
	if ws.WorkspaceID != "hc:vs-bermuda" || ws.Label != "Bermuda" {
		t.Errorf("workspace = %+v", ws)
	}
	if RunBermudaSpaceID != "hc:vs-bermuda" {
		t.Errorf("RunBermudaSpaceID = %q", RunBermudaSpaceID)
	}
	value, version := runSetParams(t, fake)
	if version != 0 {
		t.Errorf("doc.set expected version %d, want the version read (0)", version)
	}
	var doc struct {
		Spaces map[string]struct {
			Label   string `json:"label"`
			CWD     string `json:"cwd"`
			Created string `json:"created"`
		} `json:"spaces"`
	}
	if err := json.Unmarshal([]byte(value), &doc); err != nil {
		t.Fatalf("doc %s: %v", value, err)
	}
	e, ok := doc.Spaces["hc:vs-bermuda"]
	if !ok || len(doc.Spaces) != 1 || e.Label != "Bermuda" || e.CWD != "/work" {
		t.Fatalf("doc = %s, want one entry keyed by the full id", value)
	}
	if _, err := time.Parse(time.RFC3339, e.Created); err != nil {
		t.Errorf("created %q is not RFC 3339: %v", e.Created, err)
	}
	var name string
	if err := fake.RPC("doc.get")[0].Param("name", &name); err != nil || name != SpacesDocName {
		t.Errorf("read document %q (%v), want %q", name, err, SpacesDocName)
	}
}

// An entry that is already there is left exactly as it is, and the document is
// not written at all.
func TestRunEnsureSpaceLeavesAnExistingEntryAlone(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"spaces":{"hc:vs-bermuda":{"label":"Renamed","cwd":"/else","created":1700000000}}},"version":4}`))
	ws, err := h.RunEnsureSpace(context.Background(), RunBermudaSpaceID, "Bermuda", "/work")
	if err != nil {
		t.Fatal(err)
	}
	if ws.WorkspaceID != "hc:vs-bermuda" || ws.Label != "Renamed" {
		t.Errorf("workspace = %+v, want the recorded label", ws)
	}
	if n := len(fake.RPC("doc.set")); n != 0 {
		t.Errorf("doc.set called %d times for a space that exists", n)
	}
}

// Other spaces and keys written by others survive the write.
func TestRunEnsureSpaceKeepsEveryOtherEntryAndKey(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"note":"x","spaces":{"hc:vs-flow":{"label":"Flow","cwd":"/f","created":"2026-01-01T00:00:00Z","extra":[1,2]}}},"version":7}`))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":8}`))
	if _, err := h.RunEnsureSpace(context.Background(), RunBermudaSpaceID, "Bermuda", "/work"); err != nil {
		t.Fatal(err)
	}
	value, version := runSetParams(t, fake)
	if version != 7 {
		t.Errorf("doc.set expected version %d, want 7", version)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(value), &doc); err != nil {
		t.Fatal(err)
	}
	if string(doc["note"]) != `"x"` {
		t.Errorf("top-level key lost: %s", value)
	}
	var spaces map[string]json.RawMessage
	if err := json.Unmarshal(doc["spaces"], &spaces); err != nil {
		t.Fatal(err)
	}
	if len(spaces) != 2 || !strings.Contains(string(spaces["hc:vs-flow"]), `"extra":[1,2]`) || spaces["hc:vs-bermuda"] == nil {
		t.Errorf("spaces = %s, want flow untouched and bermuda added", doc["spaces"])
	}
}

// Two processes ensuring it at once: the loser's write conflicts, it reads
// again, finds the winner's entry and writes nothing. If the entry is still
// missing it writes again, with the same time.
func TestRunEnsureSpaceRetriesOnAVersionConflict(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Replies(
		herdrtest.Result(`{"value":null,"version":0}`),
		herdrtest.Result(`{"value":{"spaces":{"hc:vs-bermuda":{"label":"Bermuda","cwd":"/theirs","created":"2026-01-01T00:00:00Z"}}},"version":1}`),
	)...)
	fake.OnRPC("doc.set", herdrtest.RPCError("conflict", "stale version"))
	ws, err := h.RunEnsureSpace(context.Background(), RunBermudaSpaceID, "Bermuda", "/mine")
	if err != nil || ws.WorkspaceID != "hc:vs-bermuda" {
		t.Fatalf("RunEnsureSpace = %+v, %v", ws, err)
	}
	if n := len(fake.RPC("doc.set")); n != 1 {
		t.Errorf("doc.set called %d times, want only the one that conflicted", n)
	}

	h2, fake2 := fastHC(t)
	fake2.OnRPC("doc.get", herdrtest.Result(`{"value":null,"version":0}`))
	fake2.OnRPC("doc.set", herdrtest.Replies(herdrtest.RPCError("conflict", "stale"), herdrtest.Result(`{"version":1}`))...)
	time.Sleep(1100 * time.Millisecond) // a clock that moved between attempts would show in "created"
	if _, err := h2.RunEnsureSpace(context.Background(), RunBermudaSpaceID, "Bermuda", "/mine"); err != nil {
		t.Fatal(err)
	}
	sets := fake2.RPC("doc.set")
	if len(sets) != 2 {
		t.Fatalf("doc.set called %d times, want 2", len(sets))
	}
	if string(sets[0].Params) != string(sets[1].Params) {
		t.Errorf("the retry wrote something different:\n%s\n%s", sets[0].Params, sets[1].Params)
	}
}

func TestRunEnsureSpaceRefusesWhatItCannotSafelyWrite(t *testing.T) {
	h, fake := fastHC(t)
	for _, id := range []string{"hc:t7", "hc:spa1", "vs-bermuda", "", "hc:"} {
		if _, err := h.RunEnsureSpace(context.Background(), id, "L", "/"); err == nil {
			t.Errorf("RunEnsureSpace(%q) = nil, want an error: it is not a virtual space id", id)
		}
	}
	if n := len(fake.Calls()); n != 0 {
		t.Errorf("hc was asked %d times for ids that are not virtual spaces", n)
	}
	// A document that is not an object is somebody else's data: not overwritten.
	for _, doc := range []string{`"a string"`, `[1,2]`, `{"spaces":[1]}`, `{"spaces":"x"}`} {
		h2, fake2 := fastHC(t)
		fake2.OnRPC("doc.get", herdrtest.Result(`{"value":`+doc+`,"version":3}`))
		if _, err := h2.RunEnsureSpace(context.Background(), RunBermudaSpaceID, "Bermuda", "/w"); err == nil {
			t.Errorf("document %s: no error", doc)
		}
		if n := len(fake2.RPC("doc.set")); n != 0 {
			t.Errorf("document %s: overwritten (%d doc.set calls)", doc, n)
		}
	}
	// And a core that does not answer is an error, not a made-up space.
	h3, fake3 := fastHC(t)
	fake3.OnRPC("doc.get", herdrtest.RPCError("unavailable", "core busy"))
	if ws, err := h3.RunEnsureSpace(context.Background(), RunBermudaSpaceID, "Bermuda", "/w"); err == nil || ws != nil {
		t.Errorf("RunEnsureSpace = %+v, %v, want an error", ws, err)
	}
}
