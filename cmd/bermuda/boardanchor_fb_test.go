package main

import (
	"io"
	"os"
	"reflect"
	"testing"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
)

// The anchor's status report (R12): herdr-app's sidebar nests runs only under a
// terminal whose program reports a status, so the board reports one for as long as
// it is the anchor.

// fbTTY stands in for the board's terminal. It records each write with how many
// label calls hc had answered by then, which is the order that matters.
type fbTTY struct {
	hc     *herdrtest.Fake
	writes []fbWrite
}

type fbWrite struct {
	text   string
	labels int
}

func (f *fbTTY) Write(p []byte) (int, error) {
	f.writes = append(f.writes, fbWrite{string(p), len(f.hc.RPC("terminal.label"))})
	return len(p), nil
}

func fbOnTTY(t *testing.T, hc *herdrtest.Fake) *fbTTY {
	t.Helper()
	tty := &fbTTY{hc: hc}
	old := fbBoardTTY
	fbBoardTTY = func() io.Writer { return tty }
	t.Cleanup(func() { fbBoardTTY = old })
	return tty
}

const (
	fbWantIdle  = "\x1b]7501;state=idle:app=bermuda\x1b\\"
	fbWantClear = "\x1b]7501;state=clear\x1b\\"
)

// Reported after the labels are on and withdrawn before they come off: a terminal
// with a status and no bermuda.board label is somebody to send messages to.
func TestFBBoardReportsAStatusWhileItIsTheAnchor(t *testing.T) {
	hc := runAnchorHC(t)
	tty := fbOnTTY(t, hc)

	release := hrdBoardAnchor()
	if want := []fbWrite{{fbWantIdle, 1}}; !reflect.DeepEqual(tty.writes, want) {
		t.Fatalf("at start the terminal got %#v, want %#v", tty.writes, want)
	}
	release()
	if want := []fbWrite{{fbWantIdle, 1}, {fbWantClear, 1}}; !reflect.DeepEqual(tty.writes, want) {
		t.Fatalf("by the end the terminal got %#v, want %#v", tty.writes, want)
	}
	if n := len(hc.RPC("terminal.label")); n != 2 {
		t.Errorf("terminal.label called %d times, want the set and the removal", n)
	}
}

// Whatever is not the anchor reports nothing: not under the TUI, not outside an hc
// terminal, not when the labels did not go on.
func TestFBBoardThatIsNotTheAnchorReportsNoStatus(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T, hc *herdrtest.Fake){
		"tui backend":    func(t *testing.T, _ *herdrtest.Fake) { t.Setenv("BERMUDA_HERDR", "tui") },
		"no hc terminal": func(t *testing.T, _ *herdrtest.Fake) { t.Setenv("HC_TERMINAL_ID", "") },
		"the labels were refused": func(_ *testing.T, hc *herdrtest.Fake) {
			hc.OnRPC("terminal.label", herdrtest.RPCError("not_found", "no terminal"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			hc := runAnchorHC(t)
			tty := fbOnTTY(t, hc)
			setup(t, hc)
			hrdBoardAnchor()()
			if len(tty.writes) != 0 {
				t.Errorf("the terminal got %#v", tty.writes)
			}
		})
	}
}

// Stdout that is not a terminal is somebody's pipe or file, not the board's screen.
func TestFBBoardWritesNoStatusIntoAPipe(t *testing.T) {
	hc := runAnchorHC(t)
	out, err := captureStdout(t, func() error { hrdBoardAnchor()(); return nil })
	if err != nil || out != "" {
		t.Errorf("a piped stdout got %q (%v)", out, err)
	}
	if n := len(hc.RPC("terminal.label")); n != 2 {
		t.Errorf("terminal.label called %d times, want 2: the labels do not depend on stdout", n)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	old := os.Stdout
	os.Stdout = w
	tty := fbBoardTTY()
	os.Stdout = old
	if tty != nil {
		t.Error("a pipe passed for the board's terminal")
	}
}
