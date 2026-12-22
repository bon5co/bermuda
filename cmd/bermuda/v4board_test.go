package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/mention"
	"github.com/bon5co/bermuda/v4/internal/statefs"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// "bermuda board" from a shell with no terminal, and the board's a key, under the
// hc backend. thrAppDoc places t1 in space spa1 and t3 in spa2 ("Docs").

const (
	v4BoardStarting = `{"address":"t9","name":"bermuda-board","state":"live","labels":{"bermuda.owned":"1"},"status":null}`
	v4BoardUp       = `{"address":"t9","name":"bermuda-board","state":"live","labels":{"bermuda.owned":"1","bermuda.anchor":"1","bermuda.board":"1"},"status":{"app":"bermuda","state":"idle"}}`
	v4BoardOver     = `{"address":"t9","name":"bermuda-board","state":"finished","labels":{"bermuda.owned":"1"},"status":null}`
	v4Placed        = `{"value":{"spaces":[{"id":"spa2","name":"Docs","folder":"/w/docs","tabs":[
	 {"id":"tb2","name":"edit","root":{"id":"r2","type":"row","children":[{"id":"b3","type":"block","content":{"terminal":"t3"}}]}},
	 {"id":"tb9","name":"","root":{"id":"r9","type":"row","children":[{"id":"b9","type":"block","content":{"terminal":"t9"}}]}}]}]},"version":13}`
)

// v4Own is a terminal of the board of the store the test points bermuda at. The
// constants above carry no store, as a board from before the label did.
func v4Own(term string) string { return v4Of(term, os.Getenv("BERMUDA_STATE_DIR")) }

func v4Of(term, stateDir string) string {
	return strings.ReplaceAll(term, `"bermuda.owned":"1"`, `"bermuda.owned":"1","bermuda.store":"`+statefs.V4StoreID(stateDir)+`"`)
}

// v4OwnName is what a board of that store is called.
func v4OwnName() string { return "bermuda-board-" + statefs.V4StoreID(os.Getenv("BERMUDA_STATE_DIR")) }

// v4Env is a caller in a terminal with no board open anywhere, over a fake core
// that starts one as t9, and a fake herdr-app whose window is open or not.
func v4Env(t *testing.T, terminal string, window bool) (hc, app *herdrtest.Fake) {
	t.Helper()
	hc = thrEnv(t, terminal)
	hc.OnRPC("terminal.list", spcTermsReply())
	hc.OnRPC("terminal.get", herdrtest.Result(v4Own(v4BoardStarting)), herdrtest.Result(v4Own(v4BoardUp))).Contains(`"t9"`)
	for _, id := range []string{"t1", "t3"} {
		hc.OnRPC("terminal.get", herdrtest.Result(spcTermJSON(id, "live", "/w", nil))).Contains(`"` + id + `"`)
	}
	hc.OnCLI("run", herdrtest.Out(`{"address":"t9"}`))
	app = herdrtest.NewHerdrApp(t).Use("BERMUDA_HERDR_APP_BIN")
	if window {
		app.OnCLI("status", herdrtest.Out("{}"))
		app.OnCLI("do", herdrtest.Out("{}"))
	} else {
		gone := herdrtest.Fail(2, "herdr-app: no Herdr window at /w/herdr-app.sock")
		app.OnCLI("status", gone)
		app.OnCLI("do", gone)
	}
	return hc, app
}

func v4RunArgs(t *testing.T, hc *herdrtest.Fake) []string {
	t.Helper()
	runs := hc.CLI("run")
	if len(runs) != 1 {
		t.Fatalf("hc run was called %d times, want once: %v", len(runs), runs)
	}
	return runs[0].Args
}

func TestV4BoardWithNoTTYOpensInATerminalOfItsOwn(t *testing.T) {
	hc, _ := v4Env(t, "t3", false)
	state := os.Getenv("BERMUDA_STATE_DIR")
	t.Setenv("BERMUDA_THREAD_AGENT", "ada")
	t.Setenv("BERMUDA_RUN_DIR", "/w/runs/r1")

	out, err := captureStdout(t, v4BoardElsewhere)
	if err != nil {
		t.Fatal(err)
	}
	args := v4RunArgs(t, hc)
	line := strings.Join(args, " ")
	for _, want := range []string{"run --bg --outlive-parent --no-notify --name " + v4OwnName() + " --cwd ", " --label bermuda.store=" + statefs.V4StoreID(state) + " -- env ", " BERMUDA_STATE_DIR=" + state + " "} {
		if !strings.Contains(line, want) {
			t.Errorf("hc %s\nis missing %q", line, want)
		}
	}
	if args[len(args)-1] != "board" || !filepath.IsAbs(args[len(args)-2]) {
		t.Errorf("runs %q, want this program by its full path, then board", args[len(args)-2:])
	}
	// The caller's identity is not the board's, and no window means no space.
	for _, not := range []string{"BERMUDA_THREAD_AGENT", "BERMUDA_RUN_DIR", "BERMUDA_PID", "herdr.space", "--no-parent"} {
		if strings.Contains(line, not) {
			t.Errorf("hc %s\ncarries %q", line, not)
		}
	}
	if !strings.Contains(out, "t9") || !strings.Contains(out, "hc attach t9") {
		t.Errorf("stdout %q does not say where the board is and how to attach", out)
	}
}

func TestV4BoardIsPlacedInTheCallersSpaceWhenAWindowAnswers(t *testing.T) {
	hc, app := v4Env(t, "t3", true)
	hc.OnRPC("doc.get", herdrtest.Result(thrAppDoc), herdrtest.Result(v4Placed)).Contains(`"name":"herdr-app"`)

	out, err := captureStdout(t, v4BoardElsewhere)
	if err != nil {
		t.Fatal(err)
	}
	if line := strings.Join(v4RunArgs(t, hc), " "); !strings.Contains(line, " --keep --label herdr.space=spa2 -- ") {
		t.Errorf("hc %s\ndoes not ask for the caller's space", line)
	}
	if !strings.Contains(out, "t9") || !strings.Contains(out, "Docs") {
		t.Errorf("stdout %q does not name the terminal and the space", out)
	}
	if names := app.CLI("do tab.rename"); len(names) != 1 || !strings.Contains(names[0].Line(), `"tb9"`) {
		t.Errorf("tab.rename calls %v, want the board's own tab named", names)
	}
}

// A caller in no space of the window (its agent runs headless) still gets a board.
func TestV4BoardFromACallerInNoSpaceOpensHeadless(t *testing.T) {
	hc, _ := v4Env(t, "t5", true)
	hc.OnRPC("terminal.get", herdrtest.Result(spcTermJSON("t5", "live", "/w", map[string]string{"bermuda.space": "hc:vs-nightly"}))).Contains(`"t5"`)
	out, err := captureStdout(t, v4BoardElsewhere)
	if err != nil {
		t.Fatal(err)
	}
	if line := strings.Join(v4RunArgs(t, hc), " "); strings.Contains(line, "herdr.space") {
		t.Errorf("hc %s\nasks for a space nobody is in", line)
	}
	if !strings.Contains(out, "hc attach t9") {
		t.Errorf("stdout %q does not say how to attach", out)
	}
}

func TestV4BoardAlreadyOpenIsNamedNotOpenedAgain(t *testing.T) {
	hc, _ := v4Env(t, "t1", true)
	hc.OnRPC("terminal.list", spcTermsReply(strings.ReplaceAll(v4Own(v4BoardUp), "t9", "t4"))).Contains("bermuda.anchor")
	out, err := captureStdout(t, v4BoardElsewhere)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(hc.CLI("run")); n != 0 {
		t.Errorf("started %d boards beside the open one", n)
	}
	if !strings.Contains(out, "already open") || !strings.Contains(out, "hc attach t4") {
		t.Errorf("stdout %q does not name the open board", out)
	}
}

// Two agents at the same moment: hc refuses the second the name, and it is told
// about the first one's board.
func TestV4BoardBeingOpenedByAnotherIsNamed(t *testing.T) {
	hc, _ := v4Env(t, "t1", false)
	hc.OnCLI("run", herdrtest.CLIError("name_taken", "bermuda-board is taken"))
	hc.OnRPC("terminal.get", herdrtest.Result(v4Own(v4BoardStarting))).Contains(`"` + v4OwnName() + `"`)
	out, err := captureStdout(t, v4BoardElsewhere)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "already open") || !strings.Contains(out, "t9") {
		t.Errorf("stdout %q does not name the other board", out)
	}
}

// A killed board leaves its labels on the shell it ran in (R29). That is no board.
func TestV4BoardLabelsLeftOnAShellAreNotAnOpenBoard(t *testing.T) {
	hc, _ := v4Env(t, "t1", false)
	left := `{"address":"t4","state":"live","labels":{"bermuda.anchor":"1","bermuda.board":"1"},"status":null}`
	hc.OnRPC("terminal.list", spcTermsReply(left)).Contains("bermuda.anchor")
	if _, err := captureStdout(t, v4BoardElsewhere); err != nil {
		t.Fatal(err)
	}
	v4RunArgs(t, hc)
}

// A board's terminal the core lost (a reboot) comes back as a shell, with the name
// and the labels it had. A person may be typing in it, so it is left alone, and it
// must not be what keeps a board from opening ever again.
func TestV4BoardOpensBesideAShellAnEarlierBoardLeft(t *testing.T) {
	hc, _ := v4Env(t, "t1", false)
	left := v4Own(`{"address":"t4","name":"bermuda-board","state":"live","labels":{"bermuda.owned":"1","bermuda.anchor":"1","bermuda.board":"1"},"status":null}`)
	hc.OnRPC("terminal.list", spcTermsReply(left)).Contains("bermuda.anchor")
	hc.OnRPC("terminal.get", herdrtest.Result(left)).Contains(`"` + v4OwnName() + `"`)
	hc.OnRPC("terminal.get", herdrtest.Result(left)).Contains(`"t4"`)
	hc.OnCLI("run", herdrtest.CLIError("name_taken", "bermuda-board is taken"), herdrtest.Out(`{"address":"t9"}`))
	out, err := captureStdout(t, v4BoardElsewhere)
	if err != nil {
		t.Fatal(err)
	}
	runs := hc.CLI("run")
	if len(runs) != 2 || !strings.Contains(runs[1].Line(), "--name "+v4OwnName()+"-2 ") {
		t.Errorf("hc run calls %v, want a second one under another name", runs)
	}
	if !strings.Contains(out, "opened the board in t9") {
		t.Errorf("stdout %q", out)
	}
	if n := len(hc.CLI("kill")) + len(hc.CLI("rm")); n != 0 {
		t.Errorf("ended somebody's shell")
	}
}

func TestV4BoardThatEndsAsItStartsIsAnError(t *testing.T) {
	hc, _ := v4Env(t, "t1", false)
	hc.OnRPC("terminal.get", herdrtest.Result(v4BoardOver)).Contains(`"t9"`)
	hc.OnCLI("read", herdrtest.Out("bermuda: open store: permission denied\n"))
	hc.OnCLI("rm", herdrtest.Out(""))
	out, err := captureStdout(t, v4BoardElsewhere)
	if err == nil || !strings.Contains(err.Error(), "open store: permission denied") {
		t.Fatalf("err = %v, stdout %q, want the board's own last words", err, out)
	}
	if len(hc.CLI("rm t9")) != 1 {
		t.Error("the ended terminal was left behind")
	}
}

// board-wide and --pin are panes of the older herdr terminal program. On hc they
// used to fail with whatever running a missing herdr said.
func TestV4WideAndPinOnHCNameTheBoardCommand(t *testing.T) {
	for name, cmd := range map[string]func() error{
		"board-wide":  func() error { return boardWideCmd(nil) },
		"board --pin": func() error { return boardCmd([]string{"--pin"}) },
	} {
		t.Run(name, func(t *testing.T) {
			v4Env(t, "t1", true)
			t.Setenv("HERDR_SOCKET_PATH", "/w/herdr.sock")
			err := cmd()
			if err == nil {
				t.Fatal("want an error")
			}
			got := err.Error()
			if !strings.Contains(got, name) || !strings.Contains(got, "`bermuda board`") || strings.Contains(got, "exec") {
				t.Errorf("error %q, want one naming %s and `bermuda board`", got, name)
			}
		})
	}
}

func TestV4BoardElsewhereUnderTheTUIIsUnchanged(t *testing.T) {
	hrdIsolate(t)
	herdrtest.NewHerdr(t).Use("HERDR_BIN_PATH")
	t.Setenv("HERDR_ENV", "")
	err := v4BoardElsewhere()
	if err == nil || !strings.Contains(err.Error(), "no TTY") {
		t.Errorf("err = %v", err)
	}
	if v4TUIOnly("board --pin") != nil || v4FocusRun() != nil || v4BoardHerd() != nil {
		t.Error("the TUI backend does not get its own commands and client")
	}
}

func TestV4FocusRunOnHC(t *testing.T) {
	run := store.Run{ID: "r1", AgentName: "bm-nightly-r1", TabID: "hc:t7", RunDir: "/w/runs/r1"}
	live := spcTermJSON("t7", "live", "/w", map[string]string{"bermuda.run": "r1"})
	for _, tc := range []struct {
		name, term string
		window     bool
		run        store.Run
		want       []string
		asked      string
	}{
		// A run is headless. Measured on herdr-app 0.1.21: agent.focus answers ok for
		// a terminal with no pane and shows nothing; terminal.peek shows it.
		{"headless", live, true, run, []string{"bm-nightly-r1", "t7"}, "terminal.peek"},
		// One a person has given a pane (Keep) is gone to where it is.
		{"in a pane", live, true, run, []string{"bm-nightly-r1", "t7"}, "agent.focus"},
		{"no window", live, false, run, []string{"hc attach t7"}, "terminal.peek"},
		{"finished", strings.Replace(live, "live", "finished", 1), true, run, []string{"finished", "hc read t7"}, ""},
		{"another backend's", live, true, store.Run{ID: "r0", AgentName: "bm-old", TabID: "w1:t3"}, []string{"w1:t3"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hc, app := v4Env(t, "t1", tc.window)
			hc.OnRPC("terminal.get", herdrtest.Result(tc.term)).Contains(`"t7"`)
			if tc.name == "in a pane" {
				hc.OnRPC("doc.get", herdrtest.Result(strings.ReplaceAll(v4Placed, `"t9"`, `"t7"`))).Contains(`"name":"herdr-app"`)
			}
			focus := v4FocusRun()
			if focus == nil {
				t.Fatal("no focus on hc: the board would ask the TUI's herdr")
			}
			got, err := focus(context.Background(), tc.run)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("status %q is missing %q", got, w)
				}
			}
			if strings.Contains(got, "\n") {
				t.Errorf("status %q is more than one line", got)
			}
			calls := app.CLI("do")
			if tc.asked == "" && len(calls) != 0 {
				t.Errorf("herdr-app was asked %v, want nothing", calls)
			}
			if tc.asked != "" && (len(calls) != 1 || calls[0].Line() != "do "+tc.asked+` {"terminal":"t7"}`) {
				t.Errorf("herdr-app was asked %v, want one %s for t7", calls, tc.asked)
			}
		})
	}
}

// The herd the board is given on hc: a registered agent gets the message in its
// terminal, @all stops at the thread's space, and the board does not write to itself.
func TestV4BoardHerdOnHCReachesRegisteredAgents(t *testing.T) {
	hc, _ := v4Env(t, "t9", false) // the board's own terminal
	hc.OnRPC("terminal.list", thrTerminals(
		thrAgentJSON("t1", "/w/a", `"bermuda.name":"ada"`),
		thrAgentJSON("t3", "/w/c", `"bermuda.name":"cy"`),
		v4BoardUp))
	hc.OnCLI("send", herdrtest.Out(`{"started":true}`))
	herd := v4BoardHerd()
	if herd == nil {
		t.Fatal("no herd on hc: the board would ask the TUI's herdr who is live")
	}
	for _, tc := range []struct{ body, workspace, want string }{
		{"@ada ready", "", "told ada (hc:t1)"},
		{"@all ready", "hc:spa2", "told cy (hc:t3)"},
	} {
		before := len(hc.CLI("send"))
		res, err := mention.Deliver(context.Background(), herd, mention.Message{
			Thread: "global", Author: "handler", Body: tc.body, Workspace: tc.workspace}, mention.Me("handler"))
		if err != nil {
			t.Fatal(err)
		}
		if got := mention.Status(res); got != tc.want {
			t.Errorf("%q: %q, want %q", tc.body, got, tc.want)
		}
		if n := len(hc.CLI("send")) - before; n != 1 {
			t.Errorf("%q: typed into %d terminals, want 1", tc.body, n)
		}
	}
}

// What the help says has to be true for somebody who has only the Herdr app.
func TestV4UsageHasNoTUIPluginWording(t *testing.T) {
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	done := make(chan string)
	go func() {
		b := make([]byte, 1<<16)
		var out []byte
		for {
			n, err := r.Read(b)
			out = append(out, b[:n]...)
			if err != nil {
				break
			}
		}
		done <- string(out)
	}()
	usage()
	w.Close()
	os.Stderr = old
	text := strings.ToLower(<-done)
	for _, not := range []string{"plugin", "workspace", "pane", "herdr agent kind"} {
		if strings.Contains(text, not) {
			t.Errorf("the help still says %q", not)
		}
	}
	for _, want := range []string{"bermuda board --pin", "bermuda ensure"} {
		if !strings.Contains(text, want) {
			t.Errorf("the help lost %q", want)
		}
	}
}
