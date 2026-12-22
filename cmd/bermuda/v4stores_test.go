package main

import (
	"os"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/statefs"
)

// Two stores on one machine, each with a board (R38).

// Another store's board is neither named nor in the way: this store's is opened
// beside it, under a name of its own.
func TestV4BoardOfAnotherStoreDoesNotKeepThisOneClosed(t *testing.T) {
	hc, _ := v4Env(t, "t1", false)
	hc.OnRPC("terminal.list", spcTermsReply(
		strings.ReplaceAll(v4Of(v4BoardUp, "/w/other-store"), "t9", "t4"),
		strings.ReplaceAll(v4BoardUp, "t9", "t5"), // no label: the default store's
	)).Contains("bermuda.anchor")
	out, err := captureStdout(t, v4BoardElsewhere)
	if err != nil {
		t.Fatal(err)
	}
	if line := strings.Join(v4RunArgs(t, hc), " "); !strings.Contains(line, " --name "+v4OwnName()+" ") {
		t.Errorf("hc %s\nwant a board called %s", line, v4OwnName())
	}
	if !strings.Contains(out, "opened the board in t9") {
		t.Errorf("stdout %q", out)
	}
}

// With no store named the board is the default store's, under the plain name, and one
// that says nothing of its store, from before the label, is that store's too.
func TestV4BoardOfTheDefaultStore(t *testing.T) {
	for name, tc := range map[string]struct {
		open string
		want string
	}{
		"from before the label": {strings.ReplaceAll(v4BoardUp, "t9", "t4"), "already open in t4"},
		"another store's":       {strings.ReplaceAll(v4Of(v4BoardUp, "/w/other-store"), "t9", "t4"), "opened the board in t9"},
	} {
		t.Run(name, func(t *testing.T) {
			hc, _ := v4Env(t, "t1", false)
			t.Setenv("HOME", t.TempDir())
			t.Setenv("BERMUDA_STATE_DIR", "")
			hc.OnRPC("terminal.list", spcTermsReply(tc.open)).Contains("bermuda.anchor")
			hc.OnRPC("terminal.get", herdrtest.Result(v4BoardUp)).Contains(`"t9"`)
			out, err := captureStdout(t, v4BoardElsewhere)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, tc.want) {
				t.Errorf("stdout %q, want %q", out, tc.want)
			}
			if runs := hc.CLI("run"); len(runs) > 0 && !strings.Contains(runs[0].Line(), " --name bermuda-board --cwd ") {
				t.Errorf("hc %s\nwant the plain name for the default store", runs[0].Line())
			}
		})
	}
}

// Somebody else's terminal can hold the name. One that shows another store is passed
// over at once, not waited for as a board that is about to be this one.
func TestV4BoardNameHeldByAnotherStoreIsPassedOver(t *testing.T) {
	hc, _ := v4Env(t, "t1", false)
	other := strings.ReplaceAll(v4Of(v4BoardStarting, "/w/other-store"), "t9", "t4")
	hc.OnRPC("terminal.get", herdrtest.Result(other)).Contains(`"` + v4OwnName() + `"`)
	hc.OnCLI("run", herdrtest.CLIError("name_taken", "taken"), herdrtest.Out(`{"address":"t9"}`))
	out, err := captureStdout(t, v4BoardElsewhere)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "opened the board in t9") {
		t.Errorf("stdout %q", out)
	}
	if n := len(hc.RPC("terminal.get")); n > 3 {
		t.Errorf("%d looks: it waited for a board of another store", n)
	}
}

// The label is a hash. A path would show a project's or a person's name to whoever can
// list terminals.
func TestV4BoardLabelDoesNotShowThePath(t *testing.T) {
	hc := runAnchorHC(t)
	dir := t.TempDir() + "/acme-widget"
	t.Setenv("BERMUDA_STATE_DIR", dir)
	if err := os.Mkdir(dir, statefs.Dir); err != nil {
		t.Fatal(err)
	}
	hrdBoardAnchor()()
	_, labels := runLabelCall(t, hc.Calls()[0])
	if got := labels["bermuda.store"]; got != statefs.V4StoreID(dir) || strings.Contains(got, "acme") {
		t.Errorf("bermuda.store=%q, want %s", got, statefs.V4StoreID(dir))
	}
}
