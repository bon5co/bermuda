package main

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr"
)

// tabTitle is what a bermuda-only tab is called.
//
// Not simply "Bermuda": the sidebar prints the tab's name underneath the agent
// row, which is already called Bermuda, inside a space also called Bermuda. The
// name three times told nobody anything, so the line that has room for it says
// which of the three it is.
const tabTitle = "Bermuda TUI"

// nameOwnTab labels the tab as Bermuda when the board has it to itself.
//
// Herdr passes the tab and workspace through the environment for plugin
// commands, so this only does anything when the board was opened as a plugin
// pane. It renames only when the board is the sole pane in that tab: a tab
// shared with the user's own work is not bermuda's to rename, and a split-pane
// board sits in a tab that belongs to whatever else is in it.
//
// Under the hc backend (S4.6, R2) there is no plugin environment: the tab is the
// one that holds this process's terminal in herdr-app's layout, found in the
// core document, and it is renamed through the herdr-app window under the same
// rule — only when the board is the one terminal in it. With no window to answer
// it does nothing; a label is never worth a failed board.
//
// Deadlines on that path (S1.7): the herdr-app call is bounded by its own call
// deadline, 10 s by default, and nothing here shortens it. And the board does
// not sit behind it: the rename runs in the background and nameOwnTab waits at
// most fzTabTitleSettle for it, so a herdr-app that hangs costs the board a moment,
// not the ten seconds the call is given. The TUI path below is unchanged:
// synchronous, under its own 5 s.
func nameOwnTab(h herdr.Backend) {
	// The board decorates a TUI window and so holds the TUI client whatever the
	// backend is; an hc session needs the hc backend for this.
	if (h == nil || h.Name() != herdr.NameHC) && os.Getenv("HC_TERMINAL_ID") != "" {
		if sel := hrdBackend(); sel.Name() == herdr.NameHC {
			h = sel
		}
	}
	if h != nil && h.Name() == herdr.NameHC {
		// The backend and the terminal are read here, on the caller's goroutine:
		// what runs in the background holds values, never the environment.
		fzSettle(fzNameOwnTabInBackground(h, os.Getenv("HC_TERMINAL_ID")))
		return
	}
	tabID := os.Getenv("HERDR_TAB_ID")
	paneID := os.Getenv("HERDR_PANE_ID")
	if tabID == "" || paneID == "" {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	panes, err := h.PaneList(ctx, os.Getenv("HERDR_WORKSPACE_ID"))
	if err != nil {
		return // cosmetic: a label is never worth failing the board over
	}
	sharing := 0
	for _, p := range panes {
		if p.TabID == tabID {
			sharing++
		}
	}
	if sharing != 1 {
		return
	}
	_ = h.TabRename(ctx, tabID, tabTitle)
}

// fzTabTitleSettle is how long nameOwnTab gives the hc rename to finish before it
// lets the board go on without it.
//
// Long enough that a herdr-app that answers does so before the board draws its
// first frame, so the tab is not seen under its old name; short enough that one
// that does not answer cannot hold the board. The call itself is not cut here:
// it carries on in the background until its own deadline (S1.7).
var fzTabTitleSettle = time.Second

// fzTabTitleInFlight counts the hc renames still running in the background. Nothing
// in the program waits on it; a test joins it so a rename cannot outlive the
// environment it was started in.
var fzTabTitleInFlight sync.WaitGroup

// fzNameOwnTabInBackground starts nameOwnTabHC on its own goroutine and returns a
// channel that closes when it has finished.
//
// A panic in there ends the rename and nothing else: the label is cosmetic, and
// a goroutine nobody is waiting on must not be able to take the board down.
func fzNameOwnTabInBackground(h herdr.Backend, terminal string) <-chan struct{} {
	done := make(chan struct{})
	fzTabTitleInFlight.Add(1)
	go func() {
		defer fzTabTitleInFlight.Done()
		defer close(done)
		defer func() { _ = recover() }()
		nameOwnTabHC(h, terminal)
	}()
	return done
}

// fzSettle waits for done, but no longer than fzTabTitleSettle.
func fzSettle(done <-chan struct{}) {
	timer := time.NewTimer(fzTabTitleSettle)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	}
}

// ownTabFinder is what the hc backend offers to find the tab of a terminal.
type ownTabFinder interface {
	SpcTabOf(ctx context.Context, terminal string) (herdr.SpcTab, bool, error)
}

// nameOwnTabHC renames the tab holding terminal when that terminal is the only
// one in it (R2). Anything else — no terminal id, no layout entry, a shared tab,
// no herdr-app window — leaves it alone and says nothing.
//
// It sets no deadline of its own. Every hc and herdr-app call the backend makes
// has one (S1.7, 10 s by default), and a context with a deadline here would be
// shared by the layout read and the rename, which is how the herdr-app call used
// to be cut at 5 s instead of its own 10.
func nameOwnTabHC(h herdr.Backend, terminal string) {
	terminal = herdr.TrimHCID(terminal)
	f, ok := h.(ownTabFinder)
	if terminal == "" || !ok {
		return
	}
	ctx := context.Background()

	tab, found, err := f.SpcTabOf(ctx, terminal)
	if err != nil || !found {
		return
	}
	if len(tab.Terminals) != 1 {
		return
	}
	_ = h.TabRename(ctx, herdr.HCID(terminal), tabTitle)
}
