package main

import (
	"context"
	"os"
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
func nameOwnTab(h herdr.Backend) {
	// The board decorates a TUI window and so holds the TUI client whatever the
	// backend is; an hc session needs the hc backend for this.
	if (h == nil || h.Name() != herdr.NameHC) && os.Getenv("HC_TERMINAL_ID") != "" {
		if sel := hrdBackend(); sel.Name() == herdr.NameHC {
			h = sel
		}
	}
	if h != nil && h.Name() == herdr.NameHC {
		nameOwnTabHC(h, os.Getenv("HC_TERMINAL_ID"))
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

// ownTabFinder is what the hc backend offers to find the tab of a terminal.
type ownTabFinder interface {
	SpcTabOf(ctx context.Context, terminal string) (herdr.SpcTab, bool, error)
}

// nameOwnTabHC renames the tab holding terminal when that terminal is the only
// one in it (R2). Anything else — no terminal id, no layout entry, a shared tab,
// no herdr-app window — leaves it alone and says nothing.
func nameOwnTabHC(h herdr.Backend, terminal string) {
	terminal = herdr.TrimHCID(terminal)
	f, ok := h.(ownTabFinder)
	if terminal == "" || !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tab, found, err := f.SpcTabOf(ctx, terminal)
	if err != nil || !found {
		return
	}
	if len(tab.Terminals) != 1 {
		return
	}
	_ = h.TabRename(ctx, herdr.HCID(terminal), tabTitle)
}
