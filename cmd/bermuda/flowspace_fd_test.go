package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr"
	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/runner"
	"github.com/bon5co/bermuda/v3/internal/store"
)

const fdOtherLabel = "FLOWS:other:abc123"

// fdQuick shortens how long a space is asked after when hc does not answer.
func fdQuick(t *testing.T) {
	t.Helper()
	wait, every := fdLookFor, fdLookEvery
	fdLookFor, fdLookEvery = 200*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { fdLookFor, fdLookEvery = wait, every })
}

// fdCaught collects what would be started to outlive this process, and refuses it
// when err says so.
func fdCaught(t *testing.T, err error) *[][]string {
	t.Helper()
	var got [][]string
	old := fdStart
	fdStart = func(cmd *exec.Cmd) error {
		if cmd.SysProcAttr == nil {
			t.Error("it would die with the terminal: not started in a session of its own")
		}
		got = append(got, cmd.Args)
		return err
	}
	t.Cleanup(func() { fdStart = old })
	return &got
}

// ---- R26: whose space it is ----

func TestFDAFlowsSpaceIsKnownByItsLabel(t *testing.T) {
	made := runner.SpaceLabel("heals")
	for _, tc := range []struct {
		label, flow string
		want        bool
	}{
		{made, "heals", true},
		{runner.LabelParked(made, "verify", runner.ParkStepFailed), "heals", true},
		{runner.SpaceLabel(""), "", true},
		{"client website", "heals", false},
		{"", "heals", false},
		{"FLOWS:heals", "heals", false},
		{"FLOWS:heals:", "heals", false},
		{runner.SpaceLabel("heals-2"), "heals", false},
		{runner.SpaceLabel("heals:2"), "heals", false},
		{runner.SpaceLabel("heals"), "heals-2", false},
	} {
		if got := fdIsFlowSpace(tc.label, tc.flow); got != tc.want {
			t.Errorf("label %q, flow %q: %v, want %v", tc.label, tc.flow, got, tc.want)
		}
	}
}

func TestFDFlowCloseLeavesASpaceThatIsNotTheRunsAlone(t *testing.T) {
	s, fake := spcHC(t)
	fbHCSpace(fake)
	fake.OnRPC("doc.get", spcDocWith(2, fbSpaceID, fdOtherLabel))
	fbParkedRow(t, s, fbSpaceID, "parked")
	out, err := captureStdout(t, func() error { return flowClose([]string{"r1"}) })
	if err != nil || out != "the space of run r1 is already closed\n" {
		t.Errorf("printed %q, err %v", out, err)
	}
	if n := len(fake.CLI("")) + len(fake.RPC("doc.set")); n != 0 {
		t.Errorf("%d changes were made to a space that is not this run's", n)
	}
	if !fbThreadOpen(t, s, fbSpaceID) {
		t.Error("the thread of that space was closed")
	}
}

// Two runs of one flow label their spaces alike, and the TUI hands an id out again:
// the space a newer run is at work in is not the old run's.
func TestFDFlowCloseLeavesTheSpaceANewerRunWorksInAlone(t *testing.T) {
	s := flowStore(t)
	hrdIsolate(t)
	fake := herdrtest.NewHerdr(t).Use("HERDR_BIN_PATH")
	fake.OnCLI("workspace get w7", herdrtest.Out(`{"id":"1","result":{"workspace":{"workspace_id":"w7","label":"FLOWS:heals:newer1"}}}`))
	fake.OnCLI("workspace close", herdrtest.Out(`{"id":"1","result":{}}`))
	fbParkedRow(t, s, "w7", "parked")
	if err := s.PutRun(context.Background(), store.Run{ID: "r2", JobID: "heals", Flow: "heals", Outcome: "running", Space: "w7", StartedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	out, err := captureStdout(t, func() error { return flowClose([]string{"r1"}) })
	if err != nil || out != "the space of run r1 is already closed\n" || len(fake.CLI("workspace close")) != 0 {
		t.Errorf("printed %q, err %v, closed %v", out, err, fake.CLI("workspace close"))
	}
	if !fbThreadOpen(t, s, "w7") {
		t.Error("the thread r2 writes to was closed")
	}
}

// A look that failed says nothing about whose space it is, so nothing is closed.
func TestFDFlowCloseRefusesWhenItCannotLook(t *testing.T) {
	check := func(t *testing.T, s *store.Store, space, want string, touched func() int) {
		t.Helper()
		out, err := captureStdout(t, func() error { return flowClose([]string{"r1"}) })
		if err == nil || !strings.Contains(err.Error(), want) || out != "" {
			t.Errorf("printed %q, err %v, want the failure (%s)", out, err, want)
		}
		if n := touched(); n != 0 {
			t.Errorf("%d changes were made", n)
		}
		if !fbThreadOpen(t, s, space) {
			t.Error("the thread was closed")
		}
	}
	t.Run("hc", func(t *testing.T) {
		s, fake := spcHC(t)
		fbHCSpace(fake)
		fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "core is restarting"))
		fbParkedRow(t, s, fbSpaceID, "parked")
		check(t, s, fbSpaceID, "core is restarting", func() int { return len(fake.CLI("")) + len(fake.RPC("doc.set")) })
	})
	for name, reply := range map[string]herdrtest.Reply{
		"tui, herdr says why": herdrtest.OutExit(`{"id":"1","error":{"code":"server_busy","message":"try again"}}`, 1),
		"tui, no answer":      herdrtest.OutExit("", 1),
	} {
		t.Run(name, func(t *testing.T) {
			s := flowStore(t)
			hrdIsolate(t)
			fake := herdrtest.NewHerdr(t).Use("HERDR_BIN_PATH")
			fake.OnCLI("workspace get w7", reply)
			fake.OnCLI("workspace close", herdrtest.Out(`{"id":"1","result":{}}`))
			fbParkedRow(t, s, "w7", "parked")
			check(t, s, "w7", "close the space of run r1", func() int { return len(fake.CLI("workspace close")) })
		})
	}
}

// On hc a resume follows the same check: it neither moves into nor renames a space
// that is not its own.
func TestFDResumeDoesNotMoveIntoASpaceThatIsNotTheRuns(t *testing.T) {
	s, fake := spcHC(t)
	fake.OnRPC("doc.get", spcDocWith(2, fbSpaceID, fdOtherLabel+" · parked verify (step_failed)"))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":3}`))
	fake.OnCLI("run", herdrtest.Out(`{"address":"t9"}`))
	rec := fbParkedRow(t, s, fbSpaceID, "parked")
	var space *runner.FlowSpace
	captureStderr(t, func() { space = openFlowSpace(context.Background(), s, spcFlowDef(), &rec, "/w") })
	if space == nil || space.WorkspaceID == fbSpaceID || rec.Space != space.WorkspaceID {
		t.Errorf("space %+v, row %q, want a new space", space, rec.Space)
	}
	if got := spcWrittenLabel(t, fake, fbSpaceID); !strings.HasPrefix(got, fdOtherLabel+" · parked") {
		t.Errorf("the other space is called %q now", got)
	}
}

// ---- R32: a failed look is not "gone" ----

func TestFDResumeStopsWhenItsSpaceCannotBeLookedUp(t *testing.T) {
	fdQuick(t)
	s, fake := spcHC(t)
	marker := t.TempDir() + "/ran"
	writeFlow(t, "heals", "steps:\n  - id: verify\n    run: touch "+marker+"\n")
	fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "core is restarting"))
	before := fbParkedRow(t, s, fbSpaceID, "parked")

	err := flowResume([]string{"r1"})
	if err == nil || !strings.Contains(err.Error(), "core is restarting") || !strings.Contains(err.Error(), fbSpaceID) {
		t.Errorf("err = %v, want hc's reason and the space named", err)
	}
	if n := len(fake.RPC("doc.get")); n < 2 { // R37: at least two looks, however slow they are
		t.Errorf("asked %d times, want it tried again for a moment", n)
	}
	if n := len(fake.CLI("run")) + len(fake.RPC("doc.set")); n != 0 {
		t.Errorf("%d changes: a second space was opened", n)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a step ran")
	}
	after, err := s.Run(context.Background(), "r1")
	if err != nil || after.Outcome != "parked" || after.ParkReason != before.ParkReason || after.Space != fbSpaceID || after.Thread != before.Thread {
		t.Errorf("the row is %+v (%v), want it as it was, to be resumed again", after, err)
	}
}

// The TUI's answer to a failed look stays what it was (S1.6): a new space.
func TestFDResumeOnTheTUIStillOpensANewSpaceWhenTheLookFails(t *testing.T) {
	s := flowStore(t)
	hrdIsolate(t)
	fake := herdrtest.NewHerdr(t).Use("HERDR_BIN_PATH")
	fake.OnCLI("workspace get", herdrtest.OutExit("", 1))
	fake.OnCLI("workspace create", herdrtest.Out(`{"id":"1","result":{"workspace":{"workspace_id":"w8","label":"FLOWS:heals:new111"},"root_pane":{"pane_id":"p1","tab_id":"t1"}}}`))
	rec := fbParkedRow(t, s, "w7", "parked")
	var space *runner.FlowSpace
	captureStderr(t, func() { space = openFlowSpace(context.Background(), s, spcFlowDef(), &rec, "/w") })
	if space == nil || space.WorkspaceID != "w8" || len(fake.CLI("workspace get")) != 1 {
		t.Errorf("space %+v after %d looks, want w8 after one", space, len(fake.CLI("workspace get")))
	}
}

// ---- R33: a close from inside the space ----

// Every way a flow's space is closed can be started from a terminal in it: flow
// close, and a run resumed there that finishes, or parks with close_on_park. None of
// them ends that terminal itself.
func TestFDClosingFromInsideLeavesTheTerminalToAProcessThatOutlivesIt(t *testing.T) {
	for name, run := range map[string]func(s *store.Store, rec store.Run, space *runner.FlowSpace) error{
		"flow close": func(*store.Store, store.Run, *runner.FlowSpace) error { return flowClose([]string{"r1"}) },
		"finished": func(s *store.Store, rec store.Run, space *runner.FlowSpace) error {
			closeFlowSpace(context.Background(), s, space, spcFlowDef(), rec, &runner.FlowRun{RunID: "r1", Outcome: runner.OutcomeDone})
			return nil
		},
		"close_on_park": func(s *store.Store, rec store.Run, space *runner.FlowSpace) error {
			def := spcFlowDef()
			def.CloseOnPark = true
			parkFlowSpace(context.Background(), s, space, def, rec, &runner.FlowRun{RunID: "r1", Outcome: runner.OutcomeParked})
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, fake := spcHC(t)
			fbHCSpace(fake)
			t.Setenv("HC_TERMINAL_ID", "t8")
			started := fdCaught(t, nil)
			rec := fbParkedRow(t, s, fbSpaceID, "parked")
			out, err := captureStdout(t, func() error {
				return run(s, rec, &runner.FlowSpace{WorkspaceID: fbSpaceID, Label: "FLOWS:heals:abc123", Thread: rec.Thread})
			})
			if err != nil || (name == "flow close" && out != "closed the space of run r1\n") {
				t.Errorf("printed %q, err %v", out, err)
			}
			if n := len(fake.RPC("doc.set")); n != 1 {
				t.Errorf("the entry was written %d times, want its removal", n)
			}
			if c := fake.CLI(""); len(c) != 0 {
				t.Errorf("ran %q from inside the terminal it ends", c[0].Line())
			}
			if len(*started) != 1 {
				t.Fatalf("started %q, want one process", *started)
			}
			if a := (*started)[0]; a[len(a)-2] != "t8" || a[len(a)-3] != os.Getenv("BERMUDA_HC_BIN") {
				t.Errorf("it was given %q", a[3:])
			}
		})
	}
}

// Closed from anywhere else, nothing is left running.
func TestFDClosingFromOutsideStartsNothing(t *testing.T) {
	s, fake := spcHC(t)
	fbHCSpace(fake)
	t.Setenv("HC_TERMINAL_ID", "t1")
	started := fdCaught(t, nil)
	fbParkedRow(t, s, fbSpaceID, "parked")
	if _, err := captureStdout(t, func() error { return flowClose([]string{"r1"}) }); err != nil {
		t.Fatal(err)
	}
	if len(*started) != 0 || len(fake.CLI("kill t8")) != 1 || len(fake.CLI("rm t8")) != 1 {
		t.Errorf("started %q, ran %v", *started, fake.CLI(""))
	}
}

// Where that process cannot be started, the terminal is still ended.
func TestFDTheTerminalIsEndedFromHereWhenNothingCanBeStarted(t *testing.T) {
	s, fake := spcHC(t)
	fbHCSpace(fake)
	t.Setenv("HC_TERMINAL_ID", "t8")
	fdCaught(t, errors.New("no such program"))
	fbParkedRow(t, s, fbSpaceID, "parked")
	out, err := captureStdout(t, func() error { return flowClose([]string{"r1"}) })
	if err != nil || out == "" || len(fake.CLI("kill t8")) != 1 || len(fake.CLI("rm t8")) != 1 {
		t.Errorf("printed %q, err %v, ran %v", out, err, fake.CLI(""))
	}
}

// What it runs: it waits for the bermuda that asked, and tries again when a
// restarting core refuses.
func TestFDTheEndingScript(t *testing.T) {
	_, fake := spcHC(t)
	fake.OnCLI("kill", herdrtest.CLIError("unavailable", "core is restarting"), herdrtest.Out("{}"))
	fake.OnCLI("rm", herdrtest.CLIError("live", "t8 is live"), herdrtest.Out("{}"))
	asked := exec.Command("/bin/sleep", "1.5")
	if err := asked.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan time.Time, 1)
	go func() { _ = asked.Wait(); ended <- time.Now() }()
	started := fdCaught(t, nil)
	fdEndOwnTerminal(context.Background(), herdr.NewHC(), "hc:t8")
	args := (*started)[0]
	args[len(args)-1] = strconv.Itoa(asked.Process.Pid)
	watch := make(chan int, 1)
	// Past the moment the script leaves the last line on the screen for.
	go func() { time.Sleep(time.Second); watch <- len(fake.CLI("")) }()
	if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if n := <-watch; n != 0 {
		t.Errorf("%d calls while the bermuda that asked was still running", n)
	}
	<-ended
	var ran []string
	for _, c := range fake.CLI("") {
		ran = append(ran, c.Line())
	}
	if got := strings.Join(ran, ", "); got != "kill t8, rm t8, kill t8, rm t8" {
		t.Errorf("ran %q", got)
	}
}

// ---- R27: what a finished terminal says about its run ----

func TestFDReconcileReadsSignalAndExitCode(t *testing.T) {
	for _, tc := range []struct {
		name, reason, code, signal string
		done                       bool
		note                       string
	}{
		{"exit 0", `"exited"`, "0", "null", true, "finished without"},
		{"exit code unknown", `"exited"`, "null", "null", true, "finished without"},
		{"nothing said at all", "null", "null", "null", true, "finished without"},
		{"exit 3", `"exited"`, "3", "null", false, "exited with code 3"},
		{"exit 3, no reason", "null", "3", "null", false, "exited with code 3"},
		{"signal 9", `"exited"`, "null", "9", false, "signal 9"},
		{"signal, no reason", "null", "null", "15", false, "signal 15"},
		{"killed through hc", `"killed"`, "1", "null", false, "(killed)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newStore(t)
			h, fake := rhcBackend(t)
			fake.OnRPC("terminal.get", herdrtest.Result(`{"address":"t5","state":"finished","cwd":"/w","status":null,"labels":{"bermuda.run":"r1"},"reason":`+
				tc.reason+`,"exit_code":`+tc.code+`,"signal":`+tc.signal+`}`))
			rhcPut(t, s, store.Run{ID: "r1", JobID: "j", AgentName: "bm-j-r1", TabID: "hc:t5"})
			if _, err := reconcileRuns(context.Background(), s, h); err != nil {
				t.Fatal(err)
			}
			want, park := "parked", "orphaned"
			if tc.done {
				want, park = "done", ""
			}
			if r := rhcGet(t, s, "r1"); r.Outcome != want || r.ParkReason != park || !strings.Contains(r.Note, tc.note) {
				t.Errorf("run is %s/%s, note %q, want %s/%s and a note with %q", r.Outcome, r.ParkReason, r.Note, want, park, tc.note)
			}
		})
	}
}
