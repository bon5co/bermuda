package main

// Owner: s2 (runner on hc, S3.3).

import (
	"context"
	"io"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"github.com/bon5co/bermuda/v4/internal/herdr"
)

// runAnchorTimeout bounds the two label calls: the board is starting up or
// shutting down, and a core that does not answer must not hold either.
const runAnchorTimeout = 5 * time.Second

// The board's status report (R12). herdr-app's sidebar lists terminals whose
// program reports a status with OSC 7501, and nests a terminal's children only
// under such a row: an anchor that reports nothing has no row, and the runs
// parented to it appear nowhere.
//
// "state=clear" is what withdraws a report. hc's manual does not name it; it is
// measured on hc 0.1.23, where it is the one form of a dozen tried that takes
// the terminal's status back to null (an empty report, "state=" and "state=none"
// all leave the last one standing).
const (
	fbStatusIdle  = "\x1b]7501;state=idle:app=bermuda\x1b\\"
	fbStatusClear = "\x1b]7501;state=clear\x1b\\"
)

// fbBoardTTY is where the status report is written: stdout when it is a
// terminal, which is what the board draws on, and nil when it is not. A report
// written into a pipe or a file would be stray bytes in somebody's output and
// would reach no terminal. A variable so a test can watch what is written.
var fbBoardTTY = func() io.Writer {
	if !term.IsTerminal(os.Stdout.Fd()) {
		return nil
	}
	return os.Stdout
}

// hrdBoardAnchor is called when "bermuda board" starts and the function it
// returns when the board exits. Under the hc backend it labels the board's own
// terminal bermuda.anchor=1, bermuda.board=1 and with the store it shows (R38), and
// reports a status on it, so that store's runs show up under it in herdr-app's
// sidebar (S3.3, R12), and takes all of it back when the board exits.
//
// Best effort, and silent: the board owns the screen, and an anchor is only
// what makes runs easier to find. Under the TUI backend, or in a terminal hc
// did not start (no HC_TERMINAL_ID), it does nothing at all.
func hrdBoardAnchor() (release func()) {
	hc, ok := hrdBackend().(*herdr.HC)
	if !ok {
		return func() {}
	}
	return runAnchorTerminal(hc, os.Getenv("HC_TERMINAL_ID"), herdr.V4StoreOf(stateDir()))
}

// runAnchorTerminal labels one terminal as the anchor and the board of a store,
// reports its status, and returns the function that takes labels and status off again.
//
// The labels are removed even when setting them was not seen to succeed: a call
// that timed out may still have landed, and removing a label that is not there
// is not an error. Only these labels are touched, so anything else a person put on
// the terminal stays.
//
// The status is reported only once the labels are known to be on, and withdrawn
// before they come off. A terminal with a status and no bermuda.board label is a
// live agent to thread delivery (S2.5), which would type messages into it.
//
// Neither write can land in the middle of a frame: the first happens before the
// board starts drawing and the second after it has stopped and restored the
// screen. That also holds for SIGINT and SIGTERM, which the board's program
// turns into an ordinary return.
func runAnchorTerminal(hc *herdr.HC, terminal string, shows herdr.V4Store) func() {
	terminal = strings.TrimSpace(terminal)
	if terminal == "" {
		return func() {}
	}
	ctx, cancel := context.WithTimeout(context.Background(), runAnchorTimeout)
	_, err := hc.SetLabels(ctx, terminal, map[string]string{herdr.LabelAnchor: "1", herdr.LabelBoard: "1", herdr.V4LabelStore: shows.ID})
	cancel()
	var tty io.Writer
	if err == nil {
		tty = fbBoardTTY()
	}
	if tty != nil {
		_, _ = io.WriteString(tty, fbStatusIdle)
	}
	return func() {
		if tty != nil {
			_, _ = io.WriteString(tty, fbStatusClear)
		}
		ctx, cancel := context.WithTimeout(context.Background(), runAnchorTimeout)
		defer cancel()
		_, _ = hc.RemoveLabels(ctx, terminal, herdr.LabelAnchor, herdr.LabelBoard, herdr.V4LabelStore)
	}
}
