package main

import (
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/statefs"
)

// The board's anchor (S3.3): under hc it labels its own terminal so runs are
// parented to it, and takes the labels off again on exit. Everywhere else it
// does nothing at all.

const runAnchorTerminalJSON = `{"address":"t3","state":"live","turn":0,"labels":{}}`

// runAnchorHC selects the hc backend against a fake hc, from inside terminal t3.
func runAnchorHC(t *testing.T) *herdrtest.Fake {
	t.Helper()
	hrdIsolate(t)
	hc := herdrtest.NewHC(t).Use("BERMUDA_HC_BIN")
	t.Setenv("BERMUDA_HERDR", "hc")
	t.Setenv("HC_TERMINAL_ID", "t3")
	hc.OnRPC("terminal.label", herdrtest.Result(runAnchorTerminalJSON))
	return hc
}

func runLabelCall(t *testing.T, c herdrtest.Call) (string, map[string]string) {
	t.Helper()
	var term string
	var labels map[string]string
	if err := c.Param("terminal", &term); err != nil {
		t.Fatal(err)
	}
	if err := c.Param("labels", &labels); err != nil {
		t.Fatal(err)
	}
	return term, labels
}

func TestBoardAnchorLabelsItsOwnTerminalAndTakesTheLabelsOff(t *testing.T) {
	hc := runAnchorHC(t)

	release := hrdBoardAnchor()
	calls := hc.Calls()
	if len(calls) != 1 || !calls[0].RPC || calls[0].Method != "terminal.label" {
		t.Fatalf("at start hc was asked %+v, want one terminal.label", calls)
	}
	term, labels := runLabelCall(t, calls[0])
	if term != "t3" || len(labels) != 3 || labels["bermuda.anchor"] != "1" || labels["bermuda.board"] != "1" || labels["bermuda.store"] != statefs.V4StoreID(stateDir()) {
		t.Errorf("start: labelled %q with %v, want t3 with bermuda.anchor=1, bermuda.board=1 and its store only", term, labels)
	}

	release()
	calls = hc.Calls()
	if len(calls) != 2 {
		t.Fatalf("after release hc was asked %d things, want 2", len(calls))
	}
	term, labels = runLabelCall(t, calls[1])
	// "" is how hc removes a label; exactly these three, so anything else a person
	// put on the terminal stays.
	if term != "t3" || len(labels) != 3 {
		t.Errorf("exit: labels %v on %q, want all three removed", labels, term)
	}
	for _, k := range []string{"bermuda.anchor", "bermuda.board", "bermuda.store"} {
		if v, ok := labels[k]; !ok || v != "" {
			t.Errorf("exit: %s is not taken off in %v", k, labels)
		}
	}
	for _, c := range calls {
		if !c.RPC {
			t.Errorf("a CLI call was made: %v", c.Args)
		}
	}
}

// Whitespace around the id from the environment does not change which terminal.
func TestBoardAnchorTrimsTheTerminalID(t *testing.T) {
	hc := runAnchorHC(t)
	t.Setenv("HC_TERMINAL_ID", "  t3 \n")
	hrdBoardAnchor()()
	for _, c := range hc.Calls() {
		if term, _ := runLabelCall(t, c); term != "t3" {
			t.Errorf("labelled %q, want t3", term)
		}
	}
	if n := len(hc.Calls()); n != 2 {
		t.Errorf("%d calls, want 2", n)
	}
}

// With the TUI backend selected it is a no-op, hc reachable or not.
func TestBoardAnchorDoesNothingUnderTheTUIBackend(t *testing.T) {
	hc := runAnchorHC(t)
	herdrtest.NewHerdr(t).Use("HERDR_BIN_PATH")
	t.Setenv("BERMUDA_HERDR", "tui")

	hrdBoardAnchor()()
	if n := len(hc.Calls()); n != 0 {
		t.Errorf("hc was asked %d times under the TUI backend", n)
	}

	// The same when a pinned herdr binary decides it (what every existing test does).
	hc2 := runAnchorHC(t)
	herdrtest.NewHerdr(t).Use("HERDR_BIN_PATH")
	t.Setenv("BERMUDA_HERDR", "") // unset: step 2 of S1.2 (HERDR_BIN_PATH) beats HC_TERMINAL_ID (step 3)
	hrdBoardAnchor()()
	if n := len(hc2.Calls()); n != 0 {
		t.Errorf("hc was asked %d times with HERDR_BIN_PATH set", n)
	}
}

// A terminal hc did not start has no address to label.
func TestBoardAnchorDoesNothingOutsideAnHCTerminal(t *testing.T) {
	hc := runAnchorHC(t)
	t.Setenv("HC_TERMINAL_ID", "")
	release := hrdBoardAnchor()
	release()
	if n := len(hc.Calls()); n != 0 {
		t.Errorf("hc was asked %d times by a board that is in no hc terminal", n)
	}
	t.Setenv("HC_TERMINAL_ID", "   ")
	hrdBoardAnchor()()
	if n := len(hc.Calls()); n != 0 {
		t.Errorf("hc was asked %d times for a blank terminal id", n)
	}
}

// Nothing answering at all is not the board's problem either.
func TestBoardAnchorDoesNothingWhenNoHerdrAnswers(t *testing.T) {
	hc := runAnchorHC(t)
	t.Setenv("BERMUDA_HERDR", "bogus") // an invalid choice: every backend call fails
	herdr.ResetShared()
	hrdBoardAnchor()()
	if n := len(hc.Calls()); n != 0 {
		t.Errorf("hc was asked %d times with no backend selected", n)
	}
}

// Best effort: a core that refuses the labels does not stop the board starting
// or exiting, and the removal is still tried (a call that errored may have
// landed).
func TestBoardAnchorSurvivesAFailingCore(t *testing.T) {
	hc := runAnchorHC(t)
	hc.OnRPC("terminal.label", herdrtest.RPCError("not_found", "no terminal"))

	release := hrdBoardAnchor()
	release()
	if n := len(hc.RPC("terminal.label")); n != 2 {
		t.Errorf("terminal.label called %d times, want the set and the removal", n)
	}
}

// The release is what the board defers; running it twice is harmless.
func TestBoardAnchorReleaseIsRepeatable(t *testing.T) {
	hc := runAnchorHC(t)
	release := hrdBoardAnchor()
	release()
	release()
	if n := len(hc.RPC("terminal.label")); n != 3 {
		t.Errorf("terminal.label called %d times, want the set and two removals", n)
	}
}
