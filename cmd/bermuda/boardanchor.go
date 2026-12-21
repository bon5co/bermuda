package main

// Owner: s2 (runner on hc, S3.3).

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr"
)

// runAnchorTimeout bounds the two label calls: the board is starting up or
// shutting down, and a core that does not answer must not hold either.
const runAnchorTimeout = 5 * time.Second

// hrdBoardAnchor is called when "bermuda board" starts and the function it
// returns when the board exits. Under the hc backend it labels the board's own
// terminal bermuda.anchor=1 and bermuda.board=1 so runs show up under it in
// herdr-app's sidebar (S3.3), and removes both when the board exits.
//
// Best effort, and silent: the board owns the screen, and an anchor is only
// what makes runs easier to find. Under the TUI backend, or in a terminal hc
// did not start (no HC_TERMINAL_ID), it does nothing at all.
func hrdBoardAnchor() (release func()) {
	hc, ok := hrdBackend().(*herdr.HC)
	if !ok {
		return func() {}
	}
	return runAnchorTerminal(hc, os.Getenv("HC_TERMINAL_ID"))
}

// runAnchorTerminal labels one terminal as the anchor and the board, and
// returns the function that takes both labels off again.
//
// The labels are removed even when setting them was not seen to succeed: a call
// that timed out may still have landed, and removing a label that is not there
// is not an error. Only these two labels are touched, so anything else a person
// put on the terminal stays.
func runAnchorTerminal(hc *herdr.HC, terminal string) func() {
	terminal = strings.TrimSpace(terminal)
	if terminal == "" {
		return func() {}
	}
	ctx, cancel := context.WithTimeout(context.Background(), runAnchorTimeout)
	_, _ = hc.SetLabels(ctx, terminal, map[string]string{herdr.LabelAnchor: "1", herdr.LabelBoard: "1"})
	cancel()
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), runAnchorTimeout)
		defer cancel()
		_, _ = hc.RemoveLabels(ctx, terminal, herdr.LabelAnchor, herdr.LabelBoard)
	}
}
