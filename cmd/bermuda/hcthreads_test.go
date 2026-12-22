package main

import (
	"bytes"
	"context"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/mention"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// Threads on herdr-core, from the commands down to the stand-in hc. None of these
// tests reaches a real core: BERMUDA_HC_BIN is always a herdrtest fake.

const thrAppDoc = `{"value":{"spaces":[
 {"id":"spa1","name":"","folder":"/Users/x/Projects/bermuda","tabs":[
   {"id":"tb1","name":"","root":{"id":"r1","type":"row","children":[
      {"id":"b1","type":"block","content":{"terminal":"t1"}},
      {"id":"b2","type":"block","content":{"terminal":"t2"}}]}}]},
 {"id":"spa2","name":"Docs","folder":"/Users/x/docs","tabs":[
   {"id":"tb2","name":"edit","root":{"id":"r2","type":"row","children":[{"id":"b3","type":"block","content":{"terminal":"t3"}}]}}]}
 ]},"version":12}`

const thrSpacesDoc = `{"value":{"spaces":{"hc:vs-nightly":{"label":"Nightly","cwd":"/w/n","created":"2026-12-21T01:00:00Z"}}},"version":3}`

// thrEnv puts the process inside terminal under the hc backend, with a fake hc
// that answers the layout, and returns the fake. terminal "" means not inside a
// terminal at all.
func thrEnv(t *testing.T, terminal string) *herdrtest.Fake {
	t.Helper()
	hrdIsolate(t)
	t.Setenv("BERMUDA_STATE_DIR", t.TempDir())
	for _, k := range []string{"BERMUDA_THREAD", "BERMUDA_JOB_ID", "BERMUDA_RUN_DIR", "BERMUDA_THREAD_AGENT", "BERMUDA_ROOM_AGENT", "CLAUDE_PID"} {
		t.Setenv(k, "")
	}
	t.Setenv("BERMUDA_PID", "4242")
	t.Setenv("BERMUDA_HERDR", "hc")
	t.Setenv("HC_TERMINAL_ID", terminal)
	fake := herdrtest.NewHC(t).Use("BERMUDA_HC_BIN")
	fake.OnRPC("doc.get", herdrtest.Result(thrAppDoc)).Contains(`"name":"herdr-app"`)
	fake.OnRPC("doc.get", herdrtest.Result(thrSpacesDoc)).Contains(`"name":"bermuda-spaces"`)
	fake.OnRPC("terminal.label", herdrtest.Result(thrTermJSON("t7", "", "")))
	herdr.ResetShared()
	return fake
}

func thrTermJSON(addr, parent, labels string) string {
	p := "null"
	if parent != "" {
		p = `"` + parent + `"`
	}
	return `{"address":"` + addr + `","state":"live","parent":` + p + `,"labels":{` + labels + `},"status":null}`
}

func thrAgentJSON(addr, cwd, labels string) string {
	return `{"address":"` + addr + `","state":"live","cwd":"` + cwd + `","parent":null,"labels":{` + labels +
		`},"status":{"app":"claude-code","state":"idle"}}`
}

func thrTerminals(terms ...string) herdrtest.Reply {
	return herdrtest.Result(`{"hidden_finished":0,"machines":[],"terminals":[` + strings.Join(terms, ",") + `]}`)
}

// labelCalls returns the labels each terminal.label request set, with the
// terminal it was for.
func labelCalls(t *testing.T, fake *herdrtest.Fake) (terms []string, labels []map[string]string) {
	t.Helper()
	for _, c := range fake.RPC("terminal.label") {
		var term string
		var l map[string]string
		if err := c.Param("terminal", &term); err != nil {
			t.Fatal(err)
		}
		if err := c.Param("labels", &l); err != nil {
			t.Fatal(err)
		}
		terms, labels = append(terms, term), append(labels, l)
	}
	return terms, labels
}

// ---- S2.4: register ----

func TestThreadRegisterOnHCSetsTheNameLabelOnTheSpeakersTerminal(t *testing.T) {
	fake := thrEnv(t, "t7")
	out, err := captureStdout(t, func() error { return threadRegister([]string{"--as", "ada"}) })
	if err != nil {
		t.Fatal(err)
	}
	if want := "hc:t7 is registered as ada — @ada now reaches it\n"; out != want {
		t.Errorf("printed %q, want %q", out, want)
	}
	terms, labels := labelCalls(t, fake)
	if len(terms) == 0 {
		t.Fatal("no label was set")
	}
	for i := range terms {
		if terms[i] != "t7" || len(labels[i]) != 1 || labels[i]["bermuda.name"] != "ada" {
			t.Errorf("label call %d: terminal %q labels %v, want t7 and bermuda.name=ada", i, terms[i], labels[i])
		}
	}
}

func TestThreadRegisterClearRemovesTheNameLabel(t *testing.T) {
	fake := thrEnv(t, "t7")
	out, err := captureStdout(t, func() error { return threadRegister([]string{"--clear"}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "hc:t7 is no longer named") {
		t.Errorf("printed %q", out)
	}
	terms, labels := labelCalls(t, fake)
	if len(terms) != 1 || terms[0] != "t7" || len(labels[0]) != 1 {
		t.Fatalf("label calls: %v %v, want one for t7", terms, labels)
	}
	if v, ok := labels[0]["bermuda.name"]; !ok || v != "" {
		t.Errorf("labels = %v, want bermuda.name= (empty, which removes it)", labels[0])
	}
}

// S2.4's refusal, verbatim, whether registering or clearing, and whatever else
// the shell has set: only HC_TERMINAL_ID makes a terminal under hc.
func TestThreadRegisterOnHCOutsideATerminalFails(t *testing.T) {
	const want = "not inside a herdr terminal (HC_TERMINAL_ID unset)"
	for name, argv := range map[string][]string{"register": {"--as", "ada"}, "clear": {"--clear"}} {
		for _, pane := range []string{"", "w1R:pC"} {
			t.Run(name+" pane="+pane, func(t *testing.T) {
				fake := thrEnv(t, "")
				t.Setenv("HERDR_PANE_ID", pane)
				err := threadRegister(argv)
				if err == nil || err.Error() != want {
					t.Fatalf("err = %v, want %q", err, want)
				}
				if len(fake.Calls()) != 0 {
					t.Errorf("hc was called: %v", fake.Calls())
				}
			})
		}
	}
}

// The TUI's message is what it always was.
func TestThreadRegisterOnTheTUIOutsideAPaneFailsAsBefore(t *testing.T) {
	hrdIsolate(t)
	t.Setenv("BERMUDA_HERDR", "tui")
	err := threadRegister([]string{"--as", "ada"})
	if err == nil || !strings.HasPrefix(err.Error(), "no HERDR_PANE_ID: this is not running inside a herdr pane") {
		t.Fatalf("err = %v", err)
	}
}

// The TUI path still renames the pane with herdr agent rename.
func TestThreadRegisterOnTheTUIStillRenamesThePane(t *testing.T) {
	hrdIsolate(t)
	fake := herdrtest.NewHerdr(t).Use("HERDR_BIN_PATH")
	fake.OnCLI("agent rename", herdrtest.Out(`{"id":"1","result":{}}`))
	t.Setenv("HERDR_PANE_ID", "w1:p7")
	t.Setenv("HC_TERMINAL_ID", "t9") // set too, but HERDR_BIN_PATH pins the TUI (S1.2)
	t.Setenv("BERMUDA_THREAD_AGENT", "")
	t.Setenv("BERMUDA_PID", "4242")
	out, err := captureStdout(t, func() error { return threadRegister([]string{"--as", "ada"}) })
	if err != nil || !strings.HasPrefix(out, "w1:p7 is registered as ada") {
		t.Fatalf("out %q, err %v", out, err)
	}
	for _, c := range fake.CLI("agent rename") {
		if c.Line() != "agent rename w1:p7 ada" {
			t.Errorf("herdr was run as %q", c.Line())
		}
	}
}

// Announcing on a post is best effort: hc refusing costs the post nothing, and a
// process outside herdr does not even select a backend.
func TestAnnounceNameOnHCIsBestEffort(t *testing.T) {
	fake := thrEnv(t, "t7")
	fake.OnRPC("terminal.label", herdrtest.RPCError("unavailable", "core is restarting"))
	id, err := resolveIdentity("ada")
	if err != nil || id.Name != "ada" {
		t.Fatalf("resolveIdentity = %+v, %v; a refused label must not fail the post", id, err)
	}
	if len(fake.RPC("terminal.label")) == 0 {
		t.Error("the name was not announced")
	}
	if id.PID != "4242" {
		t.Errorf("pid = %q", id.PID)
	}
}

func TestAnnounceNameOutsideHerdrAsksNobody(t *testing.T) {
	fake := thrEnv(t, "")
	t.Setenv("HERDR_PANE_ID", "")
	if _, err := resolveIdentity("ada"); err != nil {
		t.Fatal(err)
	}
	if len(fake.Calls()) != 0 || len(fake.Processes()) != 0 {
		t.Errorf("hc was run outside herdr: %v", fake.Processes())
	}
}

func TestAnnounceNameOnHCRegistersTheTerminal(t *testing.T) {
	fake := thrEnv(t, "t7")
	t.Setenv("BERMUDA_THREAD_AGENT", "bo")
	id, err := resolveIdentity("")
	if err != nil || id.Name != "bo" {
		t.Fatalf("%+v, %v", id, err)
	}
	terms, labels := labelCalls(t, fake)
	if len(terms) != 1 || terms[0] != "t7" || labels[0]["bermuda.name"] != "bo" {
		t.Errorf("label calls = %v %v", terms, labels)
	}
}

// ---- S2.11: the claim holder id ----

func TestPIDFallsBackToTheHCTerminal(t *testing.T) {
	clearPIDEnv(t)
	t.Setenv("HC_TERMINAL_ID", "t7")
	pid, source := resolvePID()
	if pid != "hc:t7" || source != "$HC_TERMINAL_ID" {
		t.Fatalf("pid %q from %q, want hc:t7 from $HC_TERMINAL_ID", pid, source)
	}
	t.Setenv("HC_TERMINAL_ID", "hc:t8")
	if pid, _ := resolvePID(); pid != "hc:t8" {
		t.Errorf("an id already prefixed came out %q", pid)
	}
	t.Setenv("HC_TERMINAL_ID", "   ")
	if _, source := resolvePID(); source == "$HC_TERMINAL_ID" {
		t.Error("a blank HC_TERMINAL_ID was taken as an id")
	}
}

// Order, strictly the environment's: BERMUDA_PID, CLAUDE_PID, HERDR_PANE_ID, then
// the hc terminal.
func TestPIDOrderPutsTheHCTerminalLast(t *testing.T) {
	clearPIDEnv(t)
	t.Setenv("HC_TERMINAL_ID", "t7")
	t.Setenv("HERDR_PANE_ID", "pane-3")
	if pid, source := resolvePID(); pid != "pane-3" || source != "$HERDR_PANE_ID" {
		t.Errorf("with a pane and a terminal: %q from %q, want the pane", pid, source)
	}
	t.Setenv("CLAUDE_PID", "5095")
	if pid, _ := resolvePID(); pid != "5095" {
		t.Errorf("with CLAUDE_PID too: %q", pid)
	}
	t.Setenv("BERMUDA_PID", "forced")
	if pid, _ := resolvePID(); pid != "forced" {
		t.Errorf("with BERMUDA_PID too: %q", pid)
	}
	want := []string{"BERMUDA_PID", "CLAUDE_PID", "HERDR_PANE_ID", "HC_TERMINAL_ID"}
	if strings.Join(pidSources, ",") != strings.Join(want, ",") {
		t.Errorf("pidSources = %v, want %v", pidSources, want)
	}
}

// An hc agent is a different holder from every other terminal, and the same
// holder in every command it runs.
func TestInteractiveIdentityUnderHCCarriesTheTerminalAsPID(t *testing.T) {
	clearPIDEnv(t)
	t.Setenv("HC_TERMINAL_ID", "t7")
	id := withPID(store.Identity{Name: "ada"})
	if id.PID != "hc:t7" {
		t.Errorf("pid = %q", id.PID)
	}
}

// ---- S2.2/S2.3: the thread of the space ----

func TestWorkspaceThreadOnHCIsTheSpaceOfTheTerminal(t *testing.T) {
	fake := thrEnv(t, "t3")
	fake.OnRPC("terminal.get", herdrtest.Result(thrTermJSON("t3", "", "")))
	ctx := context.Background()

	id, label := currentWorkspace(ctx)
	if id != "hc:spa2" || label != "Docs" {
		t.Fatalf("currentWorkspace = %q %q, want hc:spa2 Docs", id, label)
	}
	first := workspaceThread(ctx)
	if first != "docs" {
		t.Errorf("thread = %q, want docs: one thread per space, named for its display name", first)
	}
	if second := workspaceThread(ctx); second != first {
		t.Errorf("second call gave %q, want the same thread", second)
	}
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if ws := threadWorkspace(ctx, s, first); ws != "hc:spa2" {
		t.Errorf("the thread's workspace = %q, want hc:spa2", ws)
	}
}

// A space named by its folder shows the folder's basename (S0).
func TestWorkspaceThreadOnHCNamesAnUnnamedSpaceByItsFolder(t *testing.T) {
	fake := thrEnv(t, "t1")
	fake.OnRPC("terminal.get", herdrtest.Result(thrTermJSON("t1", "", "")))
	if _, label := currentWorkspace(context.Background()); label != "bermuda" {
		t.Errorf("label = %q, want bermuda", label)
	}
}

func TestWorkspaceThreadOnHCForAVirtualSpaceTakesItsLabelFromTheRecord(t *testing.T) {
	fake := thrEnv(t, "t7")
	fake.OnRPC("terminal.get", herdrtest.Result(thrTermJSON("t7", "", `"bermuda.space":"hc:vs-nightly"`)))
	ctx := context.Background()
	id, label := currentWorkspace(ctx)
	if id != "hc:vs-nightly" || label != "Nightly" {
		t.Fatalf("currentWorkspace = %q %q", id, label)
	}
	if th := workspaceThread(ctx); th != "nightly" {
		t.Errorf("thread = %q, want nightly", th)
	}
}

// No terminal, no space, an unknown terminal, or hc failing: no thread, and the
// caller writes to global.
func TestWorkspaceThreadOnHCFallsBackToGlobalWhenThereIsNoSpace(t *testing.T) {
	ctx := context.Background()
	t.Run("no terminal", func(t *testing.T) {
		fake := thrEnv(t, "")
		t.Setenv("HERDR_PANE_ID", "w1:p1")
		if id, label := currentWorkspace(ctx); id != "" || label != "" {
			t.Errorf("= %q %q", id, label)
		}
		if len(fake.Calls()) != 0 {
			t.Errorf("hc asked: %v", fake.Calls())
		}
	})
	t.Run("terminal in no space", func(t *testing.T) {
		fake := thrEnv(t, "t50")
		fake.OnRPC("terminal.get", herdrtest.Result(thrTermJSON("t50", "", "")))
		if id := workspaceThread(ctx); id != "" {
			t.Errorf("thread = %q, want none", id)
		}
	})
	t.Run("unknown terminal", func(t *testing.T) {
		fake := thrEnv(t, "t99")
		fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal t99"))
		if id := workspaceThread(ctx); id != "" {
			t.Errorf("thread = %q, want none", id)
		}
	})
	t.Run("hc failing", func(t *testing.T) {
		fake := thrEnv(t, "t3")
		fake.OnRPC("terminal.get", herdrtest.RPCError("unavailable", "core is restarting"))
		if id := workspaceThread(ctx); id != "" {
			t.Errorf("thread = %q, want none", id)
		}
	})
	t.Run("not in herdr at all asks nobody", func(t *testing.T) {
		fake := thrEnv(t, "")
		if id := workspaceThread(ctx); id != "" {
			t.Errorf("thread = %q", id)
		}
		if len(fake.Processes()) != 0 {
			t.Errorf("a process outside herdr ran %v", fake.Processes())
		}
	})
}

// The TUI path of currentWorkspace is what it was.
func TestCurrentWorkspaceOnTheTUIStillUsesThePaneList(t *testing.T) {
	hrdIsolate(t)
	fake := herdrtest.NewHerdr(t).Use("HERDR_BIN_PATH")
	fake.OnCLI("pane list", herdrtest.Out(`{"id":"1","result":{"panes":[{"pane_id":"w1:p7","workspace_id":"w1"}]}}`))
	fake.OnCLI("workspace list", herdrtest.Out(`{"id":"1","result":{"workspaces":[{"workspace_id":"w1","label":"Main"}]}}`))
	t.Setenv("HERDR_PANE_ID", "w1:p7")
	if id, label := currentWorkspace(context.Background()); id != "w1" || label != "Main" {
		t.Fatalf("= %q %q", id, label)
	}
}

// S2.3: the SPACE column shows display names, virtual spaces included.
func TestThreadListOnHCShowsDisplayNamesInTheSpaceColumn(t *testing.T) {
	thrEnv(t, "t3")
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for ws, label := range map[string]string{"hc:spa1": "bermuda", "hc:spa2": "Docs", "hc:vs-nightly": "Nightly"} {
		if _, err := s.EnsureWorkspaceThread(ctx, ws, label); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	out, err := captureStdout(t, func() error { return threadList(nil) })
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n")[1:] {
		f := strings.Fields(line)
		if len(f) >= 2 {
			rows[f[0]] = f[1]
		}
	}
	for thread, want := range map[string]string{"bermuda": "bermuda", "docs": "Docs", "nightly": "Nightly"} {
		if rows[thread] != want {
			t.Errorf("thread %s shows space %q, want %q\n%s", thread, rows[thread], want, out)
		}
	}
}

// ---- S2.7-S2.9: what a post says ----

func thrPostIn(t *testing.T, fake *herdrtest.Fake, workspace, body string) string {
	t.Helper()
	var out strings.Builder
	announce(&out, theHerd(), store.ThreadMessage{Thread: "docs", By: store.Identity{Name: "ada"}, Body: body}, workspace)
	return out.String()
}

func TestAPostOnHCTellsTheMentionedAgentAndSaysSo(t *testing.T) {
	fake := thrEnv(t, "t3")
	fake.OnRPC("terminal.list", thrTerminals(
		thrAgentJSON("t1", "/w/a", `"bermuda.name":"bo"`),
		thrAgentJSON("t3", "/w/b", `"bermuda.name":"ada"`)))
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	got := thrPostIn(t, fake, "hc:spa2", "@bo please look")
	if !strings.Contains(got, "bermuda: told bo (hc:t1)") {
		t.Errorf("report = %q", got)
	}
	sent := fake.CLI("send")
	if len(sent) != 1 || sent[0].Args[1] != "t1" || sent[0].Args[3] != "[thread docs] ada: @bo please look" {
		t.Errorf("hc send = %v", sent)
	}
}

// S2.9, both lines, and the post is in the thread either way.
func TestAPostOnHCSaysWhenNobodyAnswersAndWhenHCCannotBeAsked(t *testing.T) {
	fake := thrEnv(t, "t3")
	fake.OnRPC("terminal.list", thrTerminals(thrAgentJSON("t1", "/w/a", `"bermuda.name":"bo"`)))
	got := thrPostIn(t, fake, "hc:spa2", "@ghost are you there")
	if !strings.Contains(got, "nobody live answers to @ghost") || !strings.Contains(got, "the message is in the thread either way") {
		t.Errorf("report = %q", got)
	}

	fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "core is restarting"))
	got = thrPostIn(t, fake, "hc:spa2", "@bo are you there")
	if !strings.Contains(got, "could not ask herdr who is live:") || !strings.Contains(got, "the message is in the thread, nobody was told") {
		t.Errorf("report = %q", got)
	}
	if len(fake.CLI("send")) != 0 {
		t.Error("something was typed")
	}
}

func TestAPostOnHCThatCannotBeDeliveredIsStillPostedAndReported(t *testing.T) {
	fake := thrEnv(t, "t3")
	fake.OnRPC("terminal.get", herdrtest.Result(thrTermJSON("t3", "", "")))
	fake.OnRPC("terminal.list", thrTerminals(
		thrAgentJSON("t1", "/w/a", `"bermuda.name":"bo"`),
		thrAgentJSON("t2", "/w/b", `"bermuda.name":"cy"`)))
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	fake.OnCLI("send t1", herdrtest.CLIError("unavailable", "t1 is still starting: its output has not settled"))
	// A shortened retry window, so the refusal is final within the test.
	t.Setenv("BERMUDA_HERDR", "hc")

	var out strings.Builder
	h := mention.FromHerdr(&herdr.HC{Bin: fake.Bin(), CallTimeout: 2 * time.Second,
		SendRetryEvery: 10 * time.Millisecond, SendRetryFor: 60 * time.Millisecond, SendTotal: 200 * time.Millisecond})
	m, err := postForTest(t, "@bo @cy go")
	if err != nil {
		t.Fatal(err)
	}
	announce(&out, h, m, "")
	got := out.String()
	if !strings.Contains(got, "not delivered: t1 is still starting: its output has not settled") {
		t.Errorf("report = %q", got)
	}
	if !strings.Contains(got, "told cy (hc:t2)") {
		t.Errorf("report = %q, want cy told although bo was not", got)
	}
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	log, err := s.ThreadLog(context.Background(), store.ThreadFilter{})
	if err != nil || len(log) != 1 || log[0].Body != "@bo @cy go" {
		t.Fatalf("thread holds %v, %v: the post is always kept", log, err)
	}
}

// postForTest posts into the store the way threadSay does and returns the message.
func postForTest(t *testing.T, body string) (store.ThreadMessage, error) {
	t.Helper()
	s, err := openStore()
	if err != nil {
		return store.ThreadMessage{}, err
	}
	defer s.Close()
	return s.ThreadPost(context.Background(), store.ThreadMessage{
		Thread: store.GlobalThread, Kind: store.KindNote, By: store.Identity{Name: "ada"}, Body: body})
}

// ---- S2.10 / S1.5: the daemon's sync ----

func thrDaemon(t *testing.T) (*daemon, *store.Store) {
	t.Helper()
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return &daemon{store: s}, s
}

func openWorkspaces(t *testing.T, s *store.Store) map[string]string {
	t.Helper()
	threads, err := s.Threads(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, th := range threads {
		out[th.WorkspaceID] = th.ID
	}
	return out
}

func sortedKeys(m map[string]string) string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return strings.Join(ks, ",")
}

func TestSyncOnHCOpensAThreadForEverySpaceRealAndVirtual(t *testing.T) {
	thrEnv(t, "t1")
	d, s := thrDaemon(t)
	d.syncWorkspaceThreads(context.Background())
	got := openWorkspaces(t, s)
	if sortedKeys(got) != ",hc:spa1,hc:spa2,hc:vs-nightly" && sortedKeys(got) != "hc:spa1,hc:spa2,hc:vs-nightly" {
		t.Fatalf("open workspaces = %v", sortedKeys(got))
	}
	for ws, want := range map[string]string{"hc:spa1": "bermuda", "hc:spa2": "docs", "hc:vs-nightly": "nightly"} {
		if got[ws] != want {
			t.Errorf("workspace %s has thread %q, want %q", ws, got[ws], want)
		}
	}
}

func TestSyncOnHCClosesOnlyHCThreadsOfSpacesThatAreGone(t *testing.T) {
	thrEnv(t, "t1")
	d, s := thrDaemon(t)
	ctx := context.Background()
	for ws, label := range map[string]string{
		"hc:spa9": "closed window", "hc:vs-old": "old flow", // hc, not live
		"w1": "tui space", // the TUI backend's
	} {
		if _, err := s.EnsureWorkspaceThread(ctx, ws, label); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.NewThread(ctx, "by-hand", "no workspace"); err != nil {
		t.Fatal(err)
	}
	out, _ := captureStdout(t, func() error { d.syncWorkspaceThreads(ctx); return nil })

	got := openWorkspaces(t, s)
	for _, gone := range []string{"hc:spa9", "hc:vs-old"} {
		if _, still := got[gone]; still {
			t.Errorf("the thread of %s is still open", gone)
		}
	}
	for _, keep := range []string{"hc:spa1", "hc:spa2", "hc:vs-nightly", "w1", ""} {
		if _, ok := got[keep]; !ok {
			t.Errorf("the thread of %q was closed or never opened; open = %v", keep, got)
		}
	}
	if !strings.Contains(out, "bermuda: space gone, thread closed-window closed") || !strings.Contains(out, "thread old-flow closed") {
		t.Errorf("output = %q", out)
	}
}

// S2.10: closing needs herdr-app's document to have answered with a space.
func TestSyncOnHCDoesNotCloseWhenTheLayoutIsEmptyOrUnreadable(t *testing.T) {
	for name, layout := range map[string]herdrtest.Reply{
		"never written":     herdrtest.Result(`{"value":null,"version":0}`),
		"no spaces":         herdrtest.Result(`{"value":{"spaces":[]},"version":2}`),
		"hc refuses":        herdrtest.RPCError("unavailable", "core is restarting"),
		"layout is garbage": herdrtest.Result(`{"value":"x","version":2}`),
	} {
		t.Run(name, func(t *testing.T) {
			fake := thrEnv(t, "t1")
			fake.OnRPC("doc.get", layout).Contains(`"name":"herdr-app"`)
			d, s := thrDaemon(t)
			ctx := context.Background()
			for _, ws := range []string{"hc:spa1", "hc:spa2", "hc:vs-nightly"} {
				if _, err := s.EnsureWorkspaceThread(ctx, ws, ws); err != nil {
					t.Fatal(err)
				}
			}
			d.syncWorkspaceThreads(ctx)
			got := openWorkspaces(t, s)
			for _, ws := range []string{"hc:spa1", "hc:spa2", "hc:vs-nightly"} {
				if _, ok := got[ws]; !ok {
					t.Errorf("the thread of %s was closed; open = %v", ws, got)
				}
			}
		})
	}
}

// Virtual spaces alone do not unlock a close.
func TestSyncOnHCWithOnlyVirtualSpacesClosesNothing(t *testing.T) {
	fake := thrEnv(t, "t1")
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"spaces":[]},"version":2}`)).Contains(`"name":"herdr-app"`)
	d, s := thrDaemon(t)
	ctx := context.Background()
	if _, err := s.EnsureWorkspaceThread(ctx, "hc:spa7", "gone?"); err != nil {
		t.Fatal(err)
	}
	d.syncWorkspaceThreads(ctx)
	got := openWorkspaces(t, s)
	if _, ok := got["hc:spa7"]; !ok {
		t.Error("the thread of a real space was closed because the layout was empty")
	}
	if _, ok := got["hc:vs-nightly"]; !ok {
		t.Error("the virtual space got no thread")
	}
}

// R3: when the record of virtual spaces cannot be read but herdr-app's layout
// answers with spaces, the threads of real spaces that vanished are still closed,
// and a virtual space's thread is neither closed nor counted live.
func TestSyncOnHCClosesVanishedRealSpacesButKeepsVirtualOnesWhenTheVirtualRecordCannotBeRead(t *testing.T) {
	fake := thrEnv(t, "t1")
	fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "core is restarting")).Contains(`"name":"bermuda-spaces"`)
	d, s := thrDaemon(t)
	ctx := context.Background()
	for _, ws := range []string{"hc:vs-nightly", "hc:vs-old", "hc:spa9"} {
		if _, err := s.EnsureWorkspaceThread(ctx, ws, ws); err != nil {
			t.Fatal(err)
		}
	}
	out, _ := captureStdout(t, func() error { d.syncWorkspaceThreads(ctx); return nil })
	got := openWorkspaces(t, s)
	if _, ok := got["hc:spa9"]; ok {
		t.Errorf("the thread of hc:spa9, a real space that is not in the layout, was left open; open = %v", got)
	}
	for _, keep := range []string{"hc:vs-nightly", "hc:vs-old"} {
		if _, ok := got[keep]; !ok {
			t.Errorf("the thread of %s was closed with the virtual record unreadable; open = %v", keep, got)
		}
	}
	if _, ok := got["hc:spa1"]; !ok {
		t.Errorf("the real spaces still get their threads; open = %v", got)
	}
	if !strings.Contains(out, "thread hc:spa9 closed") && !strings.Contains(out, "space gone") {
		t.Errorf("output = %q, want the close reported", out)
	}
}

// The same unreadable record with an unreadable or empty layout closes nothing:
// the real spaces are what the exemption stands on.
func TestSyncOnHCClosesNothingWhenTheVirtualRecordAndTheLayoutAreBothUnusable(t *testing.T) {
	fake := thrEnv(t, "t1")
	fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "core is restarting")).Contains(`"name":"bermuda-spaces"`)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"spaces":[]},"version":2}`)).Contains(`"name":"herdr-app"`)
	d, s := thrDaemon(t)
	ctx := context.Background()
	for _, ws := range []string{"hc:vs-nightly", "hc:spa9"} {
		if _, err := s.EnsureWorkspaceThread(ctx, ws, ws); err != nil {
			t.Fatal(err)
		}
	}
	d.syncWorkspaceThreads(ctx)
	got := openWorkspaces(t, s)
	for _, keep := range []string{"hc:vs-nightly", "hc:spa9"} {
		if _, ok := got[keep]; !ok {
			t.Errorf("the thread of %s was closed from a layout with no space; open = %v", keep, got)
		}
	}
}

// S1.5: the TUI backend's sync never touches an hc thread, and its own close
// still works.
func TestTheTUISyncNeverClosesAnHCThread(t *testing.T) {
	hrdIsolate(t)
	t.Setenv("BERMUDA_STATE_DIR", t.TempDir())
	fake := herdrtest.NewHerdr(t).Use("HERDR_BIN_PATH")
	fake.OnCLI("workspace list", herdrtest.Out(`{"id":"1","result":{"workspaces":[{"workspace_id":"w1","label":"Main"}]}}`))
	herdr.ResetShared()
	d, s := thrDaemon(t)
	ctx := context.Background()
	for ws, label := range map[string]string{"hc:spa1": "real", "hc:vs-nightly": "virtual", "w9": "tui space that closed"} {
		if _, err := s.EnsureWorkspaceThread(ctx, ws, label); err != nil {
			t.Fatal(err)
		}
	}
	d.syncWorkspaceThreads(ctx)
	got := openWorkspaces(t, s)
	if _, ok := got["hc:spa1"]; !ok {
		t.Error("the TUI sync closed an hc thread")
	}
	if _, ok := got["hc:vs-nightly"]; !ok {
		t.Error("the TUI sync closed a virtual-space thread")
	}
	if _, ok := got["w9"]; ok {
		t.Error("the TUI sync no longer closes the thread of a TUI workspace that is gone")
	}
	if _, ok := got["w1"]; !ok {
		t.Error("the TUI sync did not open the thread of w1")
	}
}

// ---- end to end, through the built binary ----

// thrBinary builds bermuda into dir.
func thrBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "bermuda")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

type thrRun struct {
	stdout, stderr string
	code           int
}

func thrExec(t *testing.T, bin string, env map[string]string, args ...string) thrRun {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return thrRun{o.String(), e.String(), code}
}

func TestThreadCommandsOnHCEndToEnd(t *testing.T) {
	bin := thrBinary(t)
	fake := herdrtest.NewHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(thrAppDoc)).Contains(`"name":"herdr-app"`)
	fake.OnRPC("doc.get", herdrtest.Result(thrSpacesDoc)).Contains(`"name":"bermuda-spaces"`)
	fake.OnRPC("terminal.label", herdrtest.Result(thrTermJSON("t1", "", "")))
	fake.OnRPC("terminal.get", herdrtest.Result(thrTermJSON("t1", "", "")))
	fake.OnRPC("terminal.list", thrTerminals(
		thrAgentJSON("t1", "/w/a", `"bermuda.name":"ada"`),
		thrAgentJSON("t2", "/w/b", `"bermuda.name":"bo"`),
		thrAgentJSON("t3", "/w/c", `"bermuda.name":"cy"`)))
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	base := func(terminal string) map[string]string {
		return map[string]string{
			"BERMUDA_STATE_DIR": t.TempDir(), "BERMUDA_HERDR": "hc", "BERMUDA_HC_BIN": fake.Bin(),
			"HC_TERMINAL_ID": terminal, "BERMUDA_PID": "4242",
		}
	}

	t.Run("register outside a terminal exits 1", func(t *testing.T) {
		r := thrExec(t, bin, base(""), "thread", "register", "--as", "ada")
		if r.code != 1 || r.stderr != "bermuda: not inside a herdr terminal (HC_TERMINAL_ID unset)\n" || r.stdout != "" {
			t.Fatalf("exit %d, stderr %q, stdout %q", r.code, r.stderr, r.stdout)
		}
	})

	t.Run("register inside a terminal", func(t *testing.T) {
		r := thrExec(t, bin, base("t1"), "thread", "register", "--as", "ada")
		if r.code != 0 || !strings.Contains(r.stdout, "hc:t1 is registered as ada") {
			t.Fatalf("exit %d, stderr %q, stdout %q", r.code, r.stderr, r.stdout)
		}
	})

	t.Run("a post with @all reaches the space, minus the speaker", func(t *testing.T) {
		env := base("t1")
		before := len(fake.CLI("send"))
		// t1 is in spa1 (Projects/bermuda -> "bermuda"); only t1 and t2 are placed in
		// the layout of spa1, so t3 (spa2) is outside the thread's space.
		r := thrExec(t, bin, env, "thread", "post", "--as", "ada", "@all", "standup")
		if r.code != 0 {
			t.Fatalf("exit %d, stderr %q", r.code, r.stderr)
		}
		if !strings.Contains(r.stdout, "(bermuda): @all standup") {
			t.Errorf("stdout %q: the post went to the wrong thread", r.stdout)
		}
		sent := fake.CLI("send")[before:]
		if len(sent) != 1 || sent[0].Args[1] != "t2" || sent[0].Args[3] != "[thread bermuda] ada#4242: @all standup" {
			t.Fatalf("hc send ran as %v, want one send to t2 only", sent)
		}
		if !strings.Contains(r.stderr, "bermuda: told bo (hc:t2)") {
			t.Errorf("stderr = %q", r.stderr)
		}
	})
}
