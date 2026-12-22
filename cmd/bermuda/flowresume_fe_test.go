package main

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/runner"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// feRefused resumes r1, whose first step would leave a file, and checks that the resume
// is refused with these words, that no step ran and that the row is what it was.
func feRefused(t *testing.T, s *store.Store, before store.Run, words ...string) {
	t.Helper()
	marker := t.TempDir() + "/ran"
	writeFlow(t, "heals", "steps:\n  - id: implement\n    run: touch "+marker+"\n  - id: verify\n    agent: check it\n")
	err := flowResume([]string{"r1"})
	for _, w := range words {
		if err == nil || !strings.Contains(err.Error(), w) {
			t.Errorf("err = %v, want it to say %q", err, w)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("a step ran")
	}
	after, err := s.Run(context.Background(), "r1")
	if err != nil || after.Outcome != "parked" || after.ParkReason != before.ParkReason || after.Space != before.Space || after.Thread != before.Thread {
		t.Errorf("the row is %+v (%v), want it as it was", after, err)
	}
	if steps, err := s.RunSteps(context.Background(), "r1"); err != nil || len(steps) != 0 {
		t.Errorf("steps %+v (%v), want none recorded by a resume that was refused", steps, err)
	}
}

// ---- R38 ----

func TestFEResumeOfARunOfTheOtherBackendIsRefused(t *testing.T) {
	t.Run("a TUI run, on hc", func(t *testing.T) {
		s, fake := spcHC(t)
		before := fbParkedRow(t, s, "w7", "parked")
		feRefused(t, s, before, "belongs to the tui backend", "BERMUDA_HERDR=tui bermuda flow resume r1", "w7")
		if n := len(fake.Calls()); n != 0 {
			t.Errorf("hc was asked %d times", n)
		}
	})
	t.Run("an hc run, on the TUI", func(t *testing.T) {
		s := flowStore(t)
		hrdIsolate(t)
		fake := herdrtest.NewHerdr(t).Use("HERDR_BIN_PATH")
		before := fbParkedRow(t, s, fbSpaceID, "parked")
		feRefused(t, s, before, "belongs to the hc backend", "BERMUDA_HERDR=hc bermuda flow resume r1", fbSpaceID)
		if n := len(fake.Calls()); n != 0 {
			t.Errorf("herdr was asked %d times: a second space may be open", n)
		}
	})
}

// ---- R35 ----

// Refused before anything changes: the space keeps the verdict in its name too.
func TestFEResumeIsRefusedWhileTheStepsAgentWorks(t *testing.T) {
	s, fake := spcHC(t)
	fbHCSpace(fake)
	fake.OnRPC("terminal.list", herdrtest.Result(`{"terminals":[{"address":"t5","state":"live","status":{"app":"claude-code","state":"working"},"labels":{"bermuda.run":"r1-verify","bermuda.agent":"bm-heals-verify-r1-verify"}}]}`)).Contains("r1-verify")
	before := fbParkedRow(t, s, fbSpaceID, "parked")
	if err := os.MkdirAll(runner.StepDir(runDirFor("r1"), "verify"), 0o755); err != nil {
		t.Fatal(err)
	}
	feRefused(t, s, before, "run r1 was not resumed", "step verify", "hc:t5", "still working")
	if n := len(fake.CLI("")) + len(fake.RPC("doc.set")); n != 0 {
		t.Errorf("%d changes were made", n)
	}
}

// ---- R36 ----

// The process that outlives the close ends every terminal it is given, in order, each
// for as long as it takes, and one that will not go does not keep the rest.
func TestFETheEndingScriptEndsEveryTerminalItIsGiven(t *testing.T) {
	_, fake := spcHC(t)
	fake.OnCLI("kill", herdrtest.Out("{}"))
	fake.OnCLI("rm", herdrtest.Out("{}"))
	fake.OnCLI("rm t9", herdrtest.CLIError("live", "t9 is live"), herdrtest.Out("{}"))
	started := fdCaught(t, nil)
	fdEndOwnTerminal(context.Background(), herdr.NewHC(), "hc:t9 hc:t8")
	args := (*started)[0]
	args[len(args)-1] = "999999" // the bermuda that asked has ended
	if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	var ran []string
	for _, c := range fake.CLI("") {
		ran = append(ran, c.Line())
	}
	if got := strings.Join(ran, ", "); got != "kill t9, rm t9, kill t9, rm t9, kill t8, rm t8" {
		t.Errorf("ran %q", got)
	}
}
