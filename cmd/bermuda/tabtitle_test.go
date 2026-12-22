package main

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// nameOwnTab under herdr-core (S4.6, R2): the board renames the tab that holds
// its terminal, through the herdr-app window, only when it is alone in that tab.

const ttLayout = `{"value":{"spaces":[
 {"id":"spa1","name":"Work","folder":"/w","tabs":[
   {"id":"tb1","name":"","root":{"id":"r1","type":"block","content":{"terminal":"t1"}}},
   {"id":"tb2","name":"two","root":{"id":"r2","type":"row","children":[
      {"id":"b1","type":"block","content":{"terminal":"t2"}},
      {"id":"b2","type":"block","content":{"terminal":"t3"}}]}},
   {"id":"tb3","name":"nested","root":{"id":"r3","type":"row","children":[
      {"id":"c1","type":"column","children":[{"id":"d1","type":"block","content":{"terminal":"t4"}}]}]}}]}]},"version":5}`

// ttEnv selects hc with a fake hc answering the layout and a fake herdr-app.
func ttEnv(t *testing.T, terminal string, appReply herdrtest.Reply) (hc, app *herdrtest.Fake) {
	t.Helper()
	hrdIsolate(t)
	t.Setenv("BERMUDA_HERDR", "hc")
	t.Setenv("HC_TERMINAL_ID", terminal)
	for _, k := range []string{"HERDR_TAB_ID", "HERDR_WORKSPACE_ID"} {
		t.Setenv(k, "")
	}
	hc = herdrtest.NewHC(t).Use("BERMUDA_HC_BIN")
	hc.OnRPC("doc.get", herdrtest.Result(ttLayout)).Contains(`"name":"herdr-app"`)
	app = herdrtest.NewHerdrApp(t).Use("BERMUDA_HERDR_APP_BIN")
	app.OnCLI("do", appReply)
	return hc, app
}

func ttRenames(t *testing.T, app *herdrtest.Fake) []map[string]string {
	t.Helper()
	var out []map[string]string
	for _, c := range app.CLI("do") {
		if len(c.Args) != 3 || c.Args[1] != "tab.rename" {
			t.Fatalf("unexpected herdr-app call %v", c.Args)
		}
		var p map[string]string
		if err := json.Unmarshal([]byte(c.Args[2]), &p); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

// The board holds the TUI client whatever the backend is, so that is what the
// board passes in.
func TestNameOwnTabOnHCRenamesATabTheBoardHasToItself(t *testing.T) {
	for _, tc := range []struct {
		terminal, tab string
	}{{"t1", "tb1"}, {"t4", "tb3"}} { // t4 sits in nested blocks: still alone
		t.Run(tc.terminal, func(t *testing.T) {
			_, app := ttEnv(t, tc.terminal, herdrtest.Out("{}"))
			nameOwnTab(herdrcli.New())
			got := ttRenames(t, app)
			want := []map[string]string{{"id": tc.tab, "name": tabTitle}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("herdr-app got %v, want %v", got, want)
			}
		})
	}
	t.Run("an hc backend passed in directly", func(t *testing.T) {
		_, app := ttEnv(t, "t1", herdrtest.Out("{}"))
		nameOwnTab(herdr.NewHC())
		if got := ttRenames(t, app); len(got) != 1 {
			t.Errorf("renames = %v", got)
		}
	})
	t.Run("the terminal id may carry the hc: prefix", func(t *testing.T) {
		_, app := ttEnv(t, "hc:t1", herdrtest.Out("{}"))
		nameOwnTab(herdrcli.New())
		if got := ttRenames(t, app); len(got) != 1 || got[0]["id"] != "tb1" {
			t.Errorf("renames = %v", got)
		}
	})
}

// R2: a tab shared with anything else is not the board's to rename.
func TestNameOwnTabOnHCLeavesASharedTabAlone(t *testing.T) {
	_, app := ttEnv(t, "t2", herdrtest.Out("{}"))
	nameOwnTab(herdrcli.New())
	if n := len(app.Calls()); n != 0 {
		t.Errorf("herdr-app was called %d times for a tab with two terminals: %v", n, app.Calls())
	}
}

// S4.6: no window means nothing happens, and nothing is said.
func TestNameOwnTabOnHCWithNoWindowDoesNothing(t *testing.T) {
	_, app := ttEnv(t, "t1", herdrtest.Fail(1, "herdr-app: no Herdr window at /x/herdr-app.sock: Connection refused (os error 61)"))
	nameOwnTab(herdrcli.New()) // must neither panic nor block
	if n := len(app.CLI("do")); n != 1 {
		t.Errorf("herdr-app asked %d times, want the one attempt", n)
	}
}

func TestNameOwnTabOnHCWithNothingToRename(t *testing.T) {
	t.Run("no terminal id", func(t *testing.T) {
		hc, app := ttEnv(t, "", herdrtest.Out("{}"))
		nameOwnTab(herdr.NewHC())
		if len(hc.Calls())+len(app.Calls()) != 0 {
			t.Errorf("calls: hc %v app %v", hc.Calls(), app.Calls())
		}
	})
	t.Run("terminal in no tab of the layout", func(t *testing.T) {
		_, app := ttEnv(t, "t99", herdrtest.Out("{}"))
		nameOwnTab(herdrcli.New())
		if len(app.Calls()) != 0 {
			t.Errorf("herdr-app calls %v", app.Calls())
		}
	})
	t.Run("the layout cannot be read", func(t *testing.T) {
		hc, app := ttEnv(t, "t1", herdrtest.Out("{}"))
		hc.OnRPC("doc.get", herdrtest.RPCError("unavailable", "restarting"))
		nameOwnTab(herdrcli.New())
		if len(app.Calls()) != 0 {
			t.Errorf("herdr-app calls %v", app.Calls())
		}
	})
	t.Run("the hc backend does not claim a tab it cannot find", func(t *testing.T) {
		// a Backend with no way to look a tab up
		nameOwnTabHC(herdrcli.New(), "t1")
	})
}

// The TUI path is as it was: it needs the plugin environment, and renames only a
// tab with the board as its sole pane.
func TestNameOwnTabOnTUIIsUnchanged(t *testing.T) {
	run := func(t *testing.T, panes string) (*herdrtest.Fake, *herdrcli.Client) {
		t.Helper()
		hrdIsolate(t)
		f := herdrtest.NewHerdr(t)
		f.OnCLI("pane list", herdrtest.Out(`{"id":"1","result":{"panes":`+panes+"}}"))
		f.OnCLI("tab rename", herdrtest.Out(`{"id":"1","result":{}}`))
		t.Setenv("HERDR_BIN_PATH", f.Bin())
		t.Setenv("HERDR_TAB_ID", "w1:2")
		t.Setenv("HERDR_PANE_ID", "w1:2.1")
		t.Setenv("HERDR_WORKSPACE_ID", "w1")
		return f, herdrcli.New()
	}
	t.Run("alone", func(t *testing.T) {
		f, c := run(t, `[{"pane_id":"w1:2.1","tab_id":"w1:2"},{"pane_id":"w1:3.1","tab_id":"w1:3"}]`)
		nameOwnTab(c)
		calls := f.CLI("tab rename")
		if len(calls) != 1 || !reflect.DeepEqual(calls[0].Args, []string{"tab", "rename", "w1:2", tabTitle}) {
			t.Errorf("calls = %v", f.Calls())
		}
	})
	t.Run("shared", func(t *testing.T) {
		f, c := run(t, `[{"pane_id":"w1:2.1","tab_id":"w1:2"},{"pane_id":"w1:2.2","tab_id":"w1:2"}]`)
		nameOwnTab(c)
		if n := len(f.CLI("tab rename")); n != 0 {
			t.Errorf("renamed a shared tab")
		}
	})
	t.Run("not in a plugin pane", func(t *testing.T) {
		f, c := run(t, "[]")
		t.Setenv("HERDR_TAB_ID", "")
		nameOwnTab(c)
		if len(f.Calls()) != 0 {
			t.Errorf("calls = %v", f.Calls())
		}
	})
	t.Run("a TUI session never reaches hc", func(t *testing.T) {
		f, c := run(t, `[{"pane_id":"w1:2.1","tab_id":"w1:2"}]`)
		hc := herdrtest.NewHC(t).Use("BERMUDA_HC_BIN")
		nameOwnTab(c)
		if len(hc.Calls()) != 0 || len(f.CLI("tab rename")) != 1 {
			t.Errorf("hc calls %v, herdr calls %v", hc.Calls(), f.Calls())
		}
	})
}

var _ = strings.Contains
