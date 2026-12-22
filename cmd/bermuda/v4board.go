package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/mention"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// The board under the hc backend, for whoever cannot draw it where they are and
// for the key that goes from a run to its agent.

// v4OpenBoardFor bounds opening the board as a whole. Each hc call has its own
// deadline and each wait its own bound; this is for all of them going slowly.
const v4OpenBoardFor = 45 * time.Second

// v4BoardElsewhere opens the board on behalf of a shell that has no terminal of
// its own. Under herdr-core that is a terminal hc starts for it; anywhere else it
// is openBoardElsewhere, as before.
func v4BoardElsewhere() error {
	hc, ok := hrdBackend().(*herdr.HC)
	if !ok {
		return openBoardElsewhere()
	}
	ctx, cancel := context.WithTimeout(context.Background(), v4OpenBoardFor)
	defer cancel()

	shows := herdr.V4StoreOf(stateDir())
	if addr, err := hc.V4BoardOpen(ctx, shows); err != nil {
		return fmt.Errorf("open the board: %w", err)
	} else if addr != "" {
		fmt.Printf("the board is already open in %s: %s\n", addr, v4Attach(addr))
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	// The directory is only where the board's own shell-outs start, so one that
	// cannot be read is left for hc to choose.
	cwd, _ := os.Getwd()
	b, err := hc.V4StartBoard(ctx, shows, exe, cwd)
	if err != nil {
		return err
	}
	switch {
	case b.Already:
		fmt.Printf("the board is already open in %s: %s\n", b.Address, v4Attach(b.Address))
	case !b.Ready:
		fmt.Printf("the board is starting in %s and has not drawn yet: %s\n", b.Address, v4Attach(b.Address))
	case b.Space != "":
		// The board names its own tab as it starts, which can be before the window
		// has given it one.
		nameOwnTabHC(hc, b.Address)
		fmt.Printf("opened the board in %s, in a tab of its own in the space %s\n", b.Address, b.Space)
	default:
		fmt.Printf("opened the board in %s, which no window shows: %s\n", b.Address, v4Attach(b.Address))
	}
	return nil
}

// v4Attach is how a person gets to a terminal from any shell.
func v4Attach(addr string) string { return "hc attach " + addr }

// v4TUIOnly refuses a command that places the board in the older herdr terminal
// program, when that is not the herdr in use. nil means go ahead.
func v4TUIOnly(command string) error {
	if hrdBackend().Name() != herdr.NameHC {
		return nil
	}
	return fmt.Errorf("%s places the board in the older herdr terminal program, and this is the Herdr app: use `bermuda board`", command)
}

// v4FocusRun is what the board's a key does under the hc backend: show the run's
// agent in the Herdr window, or say how to reach it when no window can. nil under
// the TUI backend, whose client the board holds itself.
func v4FocusRun() func(context.Context, store.Run) (string, error) {
	hc, ok := hrdBackend().(*herdr.HC)
	if !ok {
		return nil
	}
	return func(ctx context.Context, r store.Run) (string, error) {
		if !herdr.Owns(herdr.NameHC, r.TabID) {
			return fmt.Sprintf("this run was in %s of the older herdr terminal program, not in the Herdr app", r.TabID), nil
		}
		t, found, err := hc.SpcRunTerminal(ctx, r.TabID, r.ID, r.AgentName)
		if err != nil {
			return "", err
		}
		if !found {
			return "the agent's terminal is gone; what it left is in " + r.RunDir, nil
		}
		if !t.Live() {
			return fmt.Sprintf("the agent in %s has finished: hc read %s", t.Address, t.Address), nil
		}
		_, err = hc.AppDo(ctx, v4ShowCommand(ctx, hc, t.Address), map[string]any{"terminal": t.Address})
		switch {
		case err == nil:
			return fmt.Sprintf("showing %s (%s) in Herdr", r.AgentName, t.Address), nil
		case herdr.IsNoWindow(err):
			return "no Herdr window is open: " + v4Attach(t.Address), nil
		default:
			// Whatever kept the window from showing it, the terminal is there.
			return "Herdr could not show it: " + v4Attach(t.Address), nil
		}
	}
}

// v4ShowCommand is the herdr-app command that brings a terminal into view.
//
// agent.focus goes to the pane an agent has. A run has none unless somebody gave
// it one, and for a terminal without a pane agent.focus answers ok and shows
// nothing (measured on herdr-app 0.1.21, layout main); terminal.peek is the
// command that shows such a terminal, over the tab, with a button to keep it.
func v4ShowCommand(ctx context.Context, hc *herdr.HC, addr string) string {
	if doc, err := hc.ReadAppDoc(ctx); err == nil {
		if _, _, placed := doc.Locate(addr); placed {
			return "agent.focus"
		}
	}
	return "terminal.peek"
}

// v4BoardHerd is who an @name typed on the board can reach under the hc backend:
// the agents `bermuda thread post` reaches, by the same rules. nil under the TUI
// backend, whose client the board holds itself.
func v4BoardHerd() mention.Herd {
	hc, ok := hrdBackend().(*herdr.HC)
	if !ok {
		return nil
	}
	return mention.FromHerdr(hc)
}
