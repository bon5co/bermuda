package main

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// The hc tab title and its deadlines (S1.7): a herdr-app call has its own
// deadline, 10 s by default, and nothing in the tab-title path may shorten it;
// and a herdr-app that does not answer must not hold the board.

// fzFakes returns a fake hc that answers the layout and a fake herdr-app, and
// touches no environment, so the tests that only need them can run in parallel.
func fzFakes(t *testing.T) (hc, app *herdrtest.Fake) {
	t.Helper()
	hc = herdrtest.NewHC(t)
	hc.OnRPC("doc.get", herdrtest.Result(ttLayout)).Contains(`"name":"herdr-app"`)
	app = herdrtest.NewHerdrApp(t)
	return hc, app
}

// fzRenameCalls is how many tab.rename calls the fake herdr-app took.
func fzRenameCalls(app *herdrtest.Fake) int { return len(app.CLI("do tab.rename")) }

// A herdr-app that never answers is cut at the call deadline's default, 10 s: not
// at the 5 s the tab title used to wrap around the whole call. The real default
// is waited out here, because a shortened one cannot tell 5 s from 10.
func TestFzHungHerdrAppIsCutAtTheDefaultCallDeadline(t *testing.T) {
	t.Parallel()
	if herdr.DefaultCallTimeout != 10*time.Second {
		t.Fatalf("DefaultCallTimeout = %s, the spec (S1.7) says 10 s", herdr.DefaultCallTimeout)
	}
	hc, app := fzFakes(t)
	app.OnCLI("do", herdrtest.Hang())
	h := &herdr.HC{Bin: hc.Bin(), AppBin: app.Bin()}

	start := time.Now()
	nameOwnTabHC(h, "t1")
	elapsed := time.Since(start)

	if elapsed < 9500*time.Millisecond {
		t.Errorf("a hung herdr-app was cut after %s; its deadline is 10 s", elapsed)
	}
	if elapsed > 13*time.Second {
		t.Errorf("a hung herdr-app was waited on for %s; it must be cut at 10 s", elapsed)
	}
	if n := fzRenameCalls(app); n != 1 {
		t.Errorf("herdr-app was asked %d times, want the one attempt: %v", n, app.Calls())
	}
}

// The deadline is the backend's own, not one the tab title picks: a backend with
// a shorter one cuts the call there.
func TestFzTheTabTitleHonoursTheBackendsCallDeadline(t *testing.T) {
	t.Parallel()
	hc, app := fzFakes(t)
	app.OnCLI("do", herdrtest.Hang())
	h := &herdr.HC{Bin: hc.Bin(), AppBin: app.Bin(), CallTimeout: 400 * time.Millisecond}

	start := time.Now()
	nameOwnTabHC(h, "t1")
	elapsed := time.Since(start)

	if elapsed < 350*time.Millisecond || elapsed > 3*time.Second {
		t.Errorf("a 400 ms call deadline ended the rename after %s", elapsed)
	}
	if n := fzRenameCalls(app); n != 1 {
		t.Errorf("herdr-app asked %d times: %v", n, app.Calls())
	}
}

// A core that does not answer the layout read is cut at its own deadline too, and
// herdr-app is never asked: there is no tab to name.
func TestFzAHungLayoutReadEndsTheRenameAndNeverReachesHerdrApp(t *testing.T) {
	t.Parallel()
	hc, app := fzFakes(t)
	hc.OnRPC("doc.get", herdrtest.Hang()).Contains(`"name":"herdr-app"`)
	h := &herdr.HC{Bin: hc.Bin(), AppBin: app.Bin(), CallTimeout: 400 * time.Millisecond}

	start := time.Now()
	nameOwnTabHC(h, "t1")
	if elapsed := time.Since(start); elapsed < 350*time.Millisecond || elapsed > 3*time.Second {
		t.Errorf("a hung layout read ended the rename after %s", elapsed)
	}
	if n := len(app.Calls()); n != 0 {
		t.Errorf("herdr-app was called %d times with no tab found: %v", n, app.Calls())
	}
}

// fzBoardEnv is the environment of a board running in a herdr-core terminal, with
// the settle time shortened for the test. Everything it starts in the background
// is joined before the environment goes back.
func fzBoardEnv(t *testing.T, settle time.Duration) {
	t.Helper()
	hrdIsolate(t)
	t.Setenv("BERMUDA_HERDR", "hc")
	t.Setenv("HC_TERMINAL_ID", "t1")
	old := fzTabTitleSettle
	fzTabTitleSettle = settle
	t.Cleanup(func() { fzTabTitleSettle = old })
	t.Cleanup(fzTabTitleInFlight.Wait) // runs before the two above: cleanups are last in, first out
}

// The board is not held by a herdr-app that hangs: nameOwnTab gives the rename
// the settle time and returns, and the call goes on in the background until its
// own deadline.
func TestFzAHungHerdrAppDoesNotHoldTheBoard(t *testing.T) {
	fzBoardEnv(t, 300*time.Millisecond)
	hc, app := fzFakes(t)
	app.OnCLI("do", herdrtest.Hang())
	h := &herdr.HC{Bin: hc.Bin(), AppBin: app.Bin(), CallTimeout: 1500 * time.Millisecond}

	start := time.Now()
	nameOwnTab(h)
	returned := time.Since(start)
	if returned > time.Second {
		t.Fatalf("nameOwnTab held the board for %s with a 300 ms settle time", returned)
	}

	// The board goes on; the rename is still waiting on herdr-app.
	finished := make(chan struct{})
	go func() { fzTabTitleInFlight.Wait(); close(finished) }()
	time.Sleep(100 * time.Millisecond) // long enough for the goroutine above to have run
	select {
	case <-finished:
		t.Fatalf("the rename was over after %s, before the call's own 1.5 s deadline", returned)
	default:
	}

	<-finished
	if total := time.Since(start); total < 1400*time.Millisecond || total > 4*time.Second {
		t.Errorf("the background call ended after %s, want its own 1.5 s deadline", total)
	}
	if n := fzRenameCalls(app); n != 1 {
		t.Errorf("herdr-app was asked %d times, want 1: %v", n, app.Calls())
	}
}

// A rename that takes longer than the board will wait still lands.
func TestFzASlowRenameLandsAfterTheBoardHasGoneOn(t *testing.T) {
	fzBoardEnv(t, 200*time.Millisecond)
	hc, app := fzFakes(t)
	app.OnCLI("do", herdrtest.Out("{}").After(900*time.Millisecond))
	h := &herdr.HC{Bin: hc.Bin(), AppBin: app.Bin()}

	start := time.Now()
	nameOwnTab(h)
	if returned := time.Since(start); returned > 700*time.Millisecond {
		t.Fatalf("nameOwnTab waited %s for a rename the board would not wait for", returned)
	}
	fzTabTitleInFlight.Wait()
	if got, want := ttRenames(t, app), []map[string]string{{"id": "tb1", "name": tabTitle}}; !reflect.DeepEqual(got, want) {
		t.Errorf("herdr-app got %v, want %v", got, want)
	}
}

// A rename that finishes inside the settle time is done when nameOwnTab returns,
// as it was when the call was synchronous.
func TestFzAQuickRenameIsDoneWhenNameOwnTabReturns(t *testing.T) {
	fzBoardEnv(t, 5*time.Second)
	hc, app := fzFakes(t)
	app.OnCLI("do", herdrtest.Out("{}"))
	h := &herdr.HC{Bin: hc.Bin(), AppBin: app.Bin()}

	start := time.Now()
	nameOwnTab(h)
	if returned := time.Since(start); returned > 4*time.Second {
		t.Errorf("nameOwnTab waited %s for a rename that had finished", returned)
	}
	if n := fzRenameCalls(app); n != 1 {
		t.Errorf("herdr-app asked %d times: %v", n, app.Calls())
	}
}

// fzPanicBackend is an hc backend whose layout lookup panics.
type fzPanicBackend struct{ herdr.Backend }

func (fzPanicBackend) Name() string { return herdr.NameHC }
func (fzPanicBackend) SpcTabOf(context.Context, string) (herdr.SpcTab, bool, error) {
	panic("the layout lookup blew up")
}

// The rename runs where nobody is waiting for it, so a panic in it must end the
// rename and not the board.
func TestFzAPanicInTheBackgroundRenameDoesNotTakeTheBoardDown(t *testing.T) {
	fzBoardEnv(t, time.Second)
	nameOwnTab(fzPanicBackend{})
	fzTabTitleInFlight.Wait()
}

// fzTUIBoard sets up the TUI path: a plugin pane that is alone in its tab.
func fzTUIBoard(t *testing.T) (*herdrtest.Fake, *herdrcli.Client) {
	t.Helper()
	hrdIsolate(t)
	f := herdrtest.NewHerdr(t)
	f.OnCLI("pane list", herdrtest.Out(`{"id":"1","result":{"panes":[{"pane_id":"w1:2.1","tab_id":"w1:2"}]}}`))
	t.Setenv("HERDR_BIN_PATH", f.Bin())
	t.Setenv("HERDR_TAB_ID", "w1:2")
	t.Setenv("HERDR_PANE_ID", "w1:2.1")
	t.Setenv("HERDR_WORKSPACE_ID", "w1")
	return f, herdrcli.New()
}

// The TUI path's timing is as it was: synchronous, whatever the hc settle time.
func TestFzTheTUITabTitleStillWaitsForItsRename(t *testing.T) {
	f, c := fzTUIBoard(t)
	f.OnCLI("tab rename", herdrtest.Out(`{"id":"1","result":{}}`).After(600*time.Millisecond))
	old := fzTabTitleSettle
	fzTabTitleSettle = 50 * time.Millisecond
	t.Cleanup(func() { fzTabTitleSettle = old })

	start := time.Now()
	nameOwnTab(c)
	if elapsed := time.Since(start); elapsed < 550*time.Millisecond {
		t.Errorf("the TUI path returned after %s, before its rename answered", elapsed)
	}
	if n := len(f.CLI("tab rename")); n != 1 {
		t.Errorf("tab rename calls = %d: %v", n, f.Calls())
	}
}

// ...and its own deadline is still 5 s.
func TestFzTheTUITabTitleIsStillCutAtFiveSeconds(t *testing.T) {
	f, c := fzTUIBoard(t)
	f.OnCLI("tab rename", herdrtest.Hang())

	start := time.Now()
	nameOwnTab(c)
	if elapsed := time.Since(start); elapsed < 4500*time.Millisecond || elapsed > 8*time.Second {
		t.Errorf("a hung herdr on the TUI path was cut after %s, want 5 s", elapsed)
	}
}
