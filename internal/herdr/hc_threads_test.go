package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// thrTerm builds one terminal as terminal.list reports it.
type thrTerm struct {
	addr, name, cwd, state, parent string
	labels                         map[string]string
	app, status                    string // agent status; both "" means status null
}

func (x thrTerm) json() string {
	m := map[string]any{"address": x.addr, "labels": map[string]string{}, "state": "live", "turn": 1}
	if x.labels != nil {
		m["labels"] = x.labels
	}
	if x.name != "" {
		m["name"] = x.name
	}
	if x.cwd != "" {
		m["cwd"] = x.cwd
	}
	if x.state != "" {
		m["state"] = x.state
	}
	if x.parent != "" {
		m["parent"] = x.parent
	}
	if x.app != "" || x.status != "" {
		m["status"] = map[string]string{"app": x.app, "state": x.status}
	} else {
		m["status"] = nil
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func thrList(terms ...thrTerm) herdrtest.Reply {
	parts := make([]string, len(terms))
	for i, x := range terms {
		parts[i] = x.json()
	}
	return herdrtest.Result(`{"hidden_finished":0,"machines":[],"terminals":[` + strings.Join(parts, ",") + `]}`)
}

// ---- S2.5: live agents ----

// Live agents are live terminals that report a status or carry bermuda.name,
// minus the board's own terminal. Everything else is not somebody to talk to.
func TestAgentListKeepsOnlyWhatS25Names(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	fake.OnRPC("terminal.list", thrList(
		thrTerm{addr: "t1", cwd: "/w/a", app: "claude-code", status: "working"},                                               // status only
		thrTerm{addr: "t2", cwd: "/w/b", labels: map[string]string{"bermuda.name": "ada"}},                                    // name only
		thrTerm{addr: "t3", cwd: "/w/c"},                                                                                      // a plain shell
		thrTerm{addr: "t4", cwd: "/w/d", app: "claude-code", status: "idle", labels: map[string]string{"bermuda.board": "1"}}, // the board
		thrTerm{addr: "t5", cwd: "/w/e", state: "finished", app: "claude-code", status: "done"},                               // gone
		thrTerm{addr: "t6", cwd: "/w/f", labels: map[string]string{"bermuda.board": "0", "bermuda.name": "bo"}},               // board=0 is not the board
		thrTerm{addr: "t7", cwd: "/w/g", labels: map[string]string{"bermuda.board": "1", "bermuda.name": "x"}},                // the board, even registered
	))

	got, err := h.AgentList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, a := range got {
		ids = append(ids, a.PaneID)
	}
	if want := "hc:t1,hc:t2,hc:t6"; strings.Join(ids, ",") != want {
		t.Fatalf("agents = %v, want %s", ids, want)
	}
}

// S2.5 name: the registered label, else the terminal's own hc name, else "".
func TestAgentListNamePrecedence(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	fake.OnRPC("terminal.list", thrList(
		thrTerm{addr: "t1", name: "bm-job-r1", app: "claude-code", status: "idle", labels: map[string]string{"bermuda.name": "ada"}},
		thrTerm{addr: "t2", name: "bm-job-r2", app: "claude-code", status: "idle"},
		thrTerm{addr: "t3", app: "claude-code", status: "idle"},
	))
	got, err := h.AgentList(context.Background())
	if err != nil || len(got) != 3 {
		t.Fatalf("AgentList = %+v, %v", got, err)
	}
	for i, want := range []string{"ada", "bm-job-r2", ""} {
		if got[i].Name != want {
			t.Errorf("agent %d name = %q, want %q", i, got[i].Name, want)
		}
	}
}

func TestAgentListFields(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	fake.OnRPC("terminal.list", thrList(
		thrTerm{addr: "t1", cwd: "/w/a", app: "claude-code", status: "blocked"},
		thrTerm{addr: "t2", cwd: "/w/b", labels: map[string]string{"bermuda.name": "ada"}},
		thrTerm{addr: "t3", cwd: "/w/c", app: "codex", status: "something-new"},
	))
	got, err := h.AgentList(context.Background())
	if err != nil || len(got) != 3 {
		t.Fatalf("AgentList = %+v, %v", got, err)
	}
	a := got[0]
	if a.PaneID != "hc:t1" || a.CWD != "/w/a" || a.Agent != "claude-code" || a.AgentStatus != herdrcli.StatusBlocked || a.WorkspaceID != "hc:spa1" {
		t.Errorf("agent = %+v", a)
	}
	if got[1].AgentStatus != herdrcli.StatusUnknown || got[1].Agent != "" {
		t.Errorf("a registered terminal with no status = %+v, want unknown and no kind", got[1])
	}
	if got[2].AgentStatus != herdrcli.StatusUnknown {
		t.Errorf("a state hc may add later = %q, want unknown", got[2].AgentStatus)
	}
}

// Each state hc reports maps to the agent state of the same word.
func TestAgentStateMapping(t *testing.T) {
	for in, want := range map[string]herdrcli.AgentStatus{
		"idle": herdrcli.StatusIdle, "working": herdrcli.StatusWorking, "blocked": herdrcli.StatusBlocked,
		"done": herdrcli.StatusDone, "": herdrcli.StatusUnknown, "weird": herdrcli.StatusUnknown,
	} {
		if got := thrAgentState(in); got != want {
			t.Errorf("thrAgentState(%q) = %q, want %q", in, got, want)
		}
	}
}

// S2.2 for a listed agent, in order: label, the document, the parent.
func TestAgentListSpaceFollowsS22(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON)) // t1,t2 in spa1 "bermuda"; t3 in spa2 "Docs"
	fake.OnRPC("terminal.list", thrList(
		thrTerm{addr: "t1", app: "claude-code", status: "idle"},                                                           // doc
		thrTerm{addr: "t3", app: "claude-code", status: "idle", labels: map[string]string{"bermuda.space": "hc:vs-flow"}}, // label beats the doc's spa2
		thrTerm{addr: "t20", app: "claude-code", status: "idle", parent: "t3"},                                            // parent chain: t3's label
		thrTerm{addr: "t21", app: "claude-code", status: "idle", parent: "t1"},                                            // parent chain: t1's doc space
		thrTerm{addr: "t22", app: "claude-code", status: "idle"},                                                          // nowhere
	))
	got, err := h.AgentList(context.Background())
	if err != nil || len(got) != 5 {
		t.Fatalf("AgentList = %+v, %v", got, err)
	}
	want := map[string]string{"hc:t1": "hc:spa1", "hc:t3": "hc:vs-flow", "hc:t20": "hc:vs-flow", "hc:t21": "hc:spa1", "hc:t22": ""}
	for _, a := range got {
		if a.WorkspaceID != want[a.PaneID] {
			t.Errorf("%s is in %q, want %q", a.PaneID, a.WorkspaceID, want[a.PaneID])
		}
	}
	if n := len(fake.RPC("doc.get")); n != 1 {
		t.Errorf("the layout document was read %d times for the whole list, want once", n)
	}
	if n := len(fake.RPC("terminal.get")); n != 0 {
		t.Errorf("terminal.get ran %d times although every parent was in the list", n)
	}
}

// hc failing is not "nobody is live": the list fails, so the caller can say it
// could not ask (S2.9).
func TestAgentListFailsWhenHCFails(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "core is restarting"))
	if _, err := h.AgentList(context.Background()); err == nil || !strings.Contains(err.Error(), "core is restarting") {
		t.Fatalf("err = %v", err)
	}

	h, fake = fastHC(t)
	fake.OnRPC("terminal.list", thrList(thrTerm{addr: "t1", app: "claude-code", status: "idle"}))
	fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "no layout"))
	if _, err := h.AgentList(context.Background()); err == nil {
		t.Fatal("a space that cannot be read must fail the list, not file the agent under no space")
	}

	h = &HC{Bin: "/nonexistent/hc"}
	if _, err := h.AgentList(context.Background()); err == nil {
		t.Fatal("AgentList with no hc succeeded")
	}
}

func TestThrLiveKeepsTheRegisteredNameApartFromTheTerminalName(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	fake.OnRPC("terminal.list", thrList(
		thrTerm{addr: "t1", name: "fix-bug", cwd: "/w/a", app: "claude-code", status: "idle"},
		thrTerm{addr: "t2", name: "other", cwd: "/w/b", app: "claude-code", status: "idle", labels: map[string]string{"bermuda.name": "ada"}},
	))
	live, err := h.ThrLive(context.Background())
	if err != nil || len(live) != 2 {
		t.Fatalf("ThrLive = %+v, %v", live, err)
	}
	if live[0].Registered != "" || live[0].TermName != "fix-bug" || live[0].Name() != "fix-bug" {
		t.Errorf("unregistered terminal = %+v", live[0])
	}
	if live[1].Registered != "ada" || live[1].TermName != "other" || live[1].Name() != "ada" {
		t.Errorf("registered terminal = %+v", live[1])
	}
}

// ---- S2.7: delivery ----

func TestAgentNotifyTypesTheMessage(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnCLI("send", herdrtest.Out(`{"started":true,"status":"working","turn":2}`))
	text := "[thread bermuda] ada: @bo hello"
	if err := h.AgentNotify(context.Background(), "hc:t7", text); err != nil {
		t.Fatal(err)
	}
	calls := fake.CLI("send")
	if len(calls) != 1 || len(calls[0].Args) != 4 || calls[0].Args[1] != "t7" || calls[0].Args[3] != text {
		t.Fatalf("hc was run as %v, want send t7 -- %q", calls, text)
	}
}

// "unavailable" is retried until the terminal settles; nothing was typed by the
// refusals, so the text arrives once.
func TestAgentNotifyRetriesUnavailableThenDelivers(t *testing.T) {
	h, fake := fastHC(t)
	// A window far wider than the refusals need, so how fast the stand-in runs
	// under load cannot change how many refusals come before the delivery.
	h.SendRetryEvery, h.SendRetryFor, h.SendTotal = 10*time.Millisecond, 30*time.Second, 60*time.Second
	fake.OnCLI("send", herdrtest.Replies(
		herdrtest.Repeat(herdrtest.CLIError("unavailable", "t7 is still starting: its output has not settled"), 3),
		herdrtest.Out(`{"started":true}`))...)
	if err := h.AgentNotify(context.Background(), "hc:t7", "hi"); err != nil {
		t.Fatalf("err = %v, want delivery after the terminal settled", err)
	}
	if n := len(fake.CLI("send")); n != 4 {
		t.Errorf("hc send ran %d times, want 3 refusals and 1 delivery", n)
	}
}

// A target that never settles is "not delivered: <hc's message>", and the error
// still says it was the unavailable refusal.
func TestAgentNotifyReportsNotDeliveredWithHCsMessage(t *testing.T) {
	h, fake := fastHC(t)
	// The retry window ends it, not the total.
	h.SendRetryEvery, h.SendRetryFor, h.SendTotal = 10*time.Millisecond, 400*time.Millisecond, time.Minute
	fake.OnCLI("send", herdrtest.CLIError("unavailable", "t7 is still starting: its output has not settled"))
	start := time.Now()
	err := h.AgentNotify(context.Background(), "hc:t7", "hi")
	if err == nil {
		t.Fatal("a send that never went through succeeded")
	}
	if want := "not delivered: t7 is still starting: its output has not settled"; err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
	var nd *ThrNotDelivered
	if !errors.As(err, &nd) || !IsKind(err, "unavailable") {
		t.Errorf("error %v does not unwrap to the unavailable refusal", err)
	}
	if n := len(fake.CLI("send")); n < 2 {
		t.Errorf("hc send ran %d times in %v, want it retried", n, time.Since(start))
	}
	// Ended by the 400 ms retry window and not left to run to the one-minute
	// total; the bound is loose because a stand-in process is slow under load.
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("gave up after %v, want the retry window (%v) to end it", d, h.SendRetryFor)
	}
}

// Any other refusal is final: retrying "not_found" would only delay the report.
func TestAgentNotifyDoesNotRetryOtherErrors(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnCLI("send", herdrtest.CLIError("not_found", "no terminal t9"))
	err := h.AgentNotify(context.Background(), "hc:t9", "hi")
	if err == nil || err.Error() != "not delivered: no terminal t9" || !IsNotFound(err) {
		t.Fatalf("err = %v", err)
	}
	if n := len(fake.CLI("send")); n != 1 {
		t.Errorf("hc send ran %d times for a terminal that does not exist", n)
	}
}

// The total per target caps the whole thing, even when the retry window is
// longer.
func TestAgentNotifyNeverSpendsMoreThanTheTotalOnOneTarget(t *testing.T) {
	h, fake := fastHC(t)
	h.SendRetryEvery, h.SendRetryFor, h.SendTotal = 10*time.Millisecond, time.Minute, 2*time.Second
	fake.OnCLI("send", herdrtest.CLIError("unavailable", "still starting"))
	start := time.Now()
	err := h.AgentNotify(context.Background(), "hc:t7", "hi")
	if err == nil || !strings.HasPrefix(err.Error(), "not delivered: ") {
		t.Fatalf("err = %v", err)
	}
	d := time.Since(start)
	// Uncapped, the one-minute retry window would run for a minute.
	if d > 20*time.Second {
		t.Errorf("spent %v on one target, want about the %v total", d, h.SendTotal)
	}
	// And the cap is what stops it, not the first refusal: it kept trying for
	// most of the total (time only runs longer under load, so this bound is safe).
	if d < time.Second || len(fake.CLI("send")) < 3 {
		t.Errorf("stopped after %v and %d attempts, want it to keep retrying until about the %v total",
			d, len(fake.CLI("send")), h.SendTotal)
	}
}

// A refusal with no message of its own still reads "not delivered: <something>".
func TestAgentNotifyWithoutAnErrorMessage(t *testing.T) {
	h := &HC{Bin: "/nonexistent/hc"}
	err := h.AgentNotify(context.Background(), "hc:t7", "hi")
	if err == nil || !strings.HasPrefix(err.Error(), "not delivered: ") || len(err.Error()) <= len("not delivered: ") {
		t.Fatalf("err = %v", err)
	}
}

// S2.7's numbers, as the defaults an HC with nothing set uses.
func TestS27DefaultsAreOneSecondFifteenAndTwenty(t *testing.T) {
	if DefaultSendRetryEvery != time.Second || DefaultSendRetryFor != 15*time.Second || DefaultSendTotal != 20*time.Second {
		t.Fatalf("retry every %v for %v, total %v; want 1s, 15s, 20s", DefaultSendRetryEvery, DefaultSendRetryFor, DefaultSendTotal)
	}
	h := &HC{}
	if h.sendRetryEvery() != time.Second || h.sendRetryFor() != 15*time.Second || h.sendTotal() != 20*time.Second {
		t.Errorf("an HC with nothing set retries every %v for %v with total %v", h.sendRetryEvery(), h.sendRetryFor(), h.sendTotal())
	}
}

// ---- S3.2 on the thread side: a name resolves ----

func TestAgentTargetsAcceptNamesAsWellAsIDs(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", thrList())
	fake.OnRPC("terminal.list", thrList(thrTerm{addr: "t7", labels: map[string]string{"bermuda.agent": "job-1"}})).Contains(`"bermuda.agent":"job-1"`)
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))

	if err := h.AgentNotify(context.Background(), "job-1", "hi"); err != nil {
		t.Fatal(err)
	}
	if c := fake.CLI("send"); len(c) != 1 || c[0].Args[1] != "t7" {
		t.Fatalf("send went to %v, want the terminal labelled bermuda.agent=job-1 (t7)", c)
	}
	// No such agent label: hc is handed the name as it is and resolves it itself.
	if err := h.AgentNotify(context.Background(), "some-terminal-name", "hi"); err != nil {
		t.Fatal(err)
	}
	if c := fake.CLI("send"); len(c) != 2 || c[1].Args[1] != "some-terminal-name" {
		t.Fatalf("send went to %v, want the bare name passed on", c)
	}
	// An hc: id is an address: no lookup at all.
	before := len(fake.RPC("terminal.list"))
	if err := h.AgentNotify(context.Background(), "hc:t3", "hi"); err != nil {
		t.Fatal(err)
	}
	if after := len(fake.RPC("terminal.list")); after != before {
		t.Errorf("an hc: id cost %d terminal.list calls", after-before)
	}
}

// A finished terminal that once held the name is not the agent.
func TestAgentTargetSkipsAFinishedTerminalOfThatName(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", thrList(
		thrTerm{addr: "t3", state: "finished", labels: map[string]string{"bermuda.agent": "job-1"}},
		thrTerm{addr: "t8", labels: map[string]string{"bermuda.agent": "job-1"}},
	))
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	if err := h.AgentNotify(context.Background(), "job-1", "hi"); err != nil {
		t.Fatal(err)
	}
	if c := fake.CLI("send"); len(c) != 1 || c[0].Args[1] != "t8" {
		t.Fatalf("send went to %v, want the live t8", c)
	}
}

// ---- S2.4: register ----

func TestAgentRenameSetsTheNameLabelAndClearRemovesIt(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.label", herdrtest.Result(thrTerm{addr: "t7"}.json()))

	if err := h.AgentRename(context.Background(), "hc:t7", "  ada "); err != nil {
		t.Fatal(err)
	}
	if err := h.AgentClearName(context.Background(), "hc:t7"); err != nil {
		t.Fatal(err)
	}
	calls := fake.RPC("terminal.label")
	if len(calls) != 2 {
		t.Fatalf("terminal.label sent %d times", len(calls))
	}
	var term string
	var set, cleared map[string]string
	calls[0].Param("terminal", &term)
	calls[0].Param("labels", &set)
	calls[1].Param("labels", &cleared)
	if term != "t7" || len(set) != 1 || set["bermuda.name"] != "ada" {
		t.Errorf("rename sent terminal %q labels %v, want t7 and bermuda.name=ada", term, set)
	}
	if v, ok := cleared["bermuda.name"]; !ok || v != "" || len(cleared) != 1 {
		t.Errorf("clear sent %v, want bermuda.name with an empty value", cleared)
	}
}

func TestAgentRenameRefusesAnEmptyNameAndReportsAMissingTerminal(t *testing.T) {
	h, fake := fastHC(t)
	if err := h.AgentRename(context.Background(), "hc:t7", "  "); err == nil {
		t.Error("renamed to an empty name; that is what clear is for")
	}
	if len(fake.Calls()) != 0 {
		t.Errorf("hc was called for an empty name: %v", fake.Calls())
	}
	fake.OnRPC("terminal.label", herdrtest.RPCError("not_found", "no terminal t99"))
	if err := h.AgentRename(context.Background(), "hc:t99", "ada"); !IsNotFound(err) {
		t.Errorf("err = %v, want not_found", err)
	}
	if err := h.AgentClearName(context.Background(), "hc:t99"); !IsNotFound(err) {
		t.Errorf("err = %v, want not_found", err)
	}
}

// ---- S2.3: spaces ----

func TestWorkspaceListIsTheSpacesOfTheLayoutWithDisplayNames(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	got, err := h.thrWorkspaceList(context.Background())
	if err != nil || len(got) != 2 {
		t.Fatalf("thrWorkspaceList = %+v, %v", got, err)
	}
	if got[0].WorkspaceID != "hc:spa1" || got[0].Label != "bermuda" || got[1].WorkspaceID != "hc:spa2" || got[1].Label != "Docs" {
		t.Errorf("spaces = %+v, want hc:spa1 bermuda (folder basename) and hc:spa2 Docs", got)
	}
}

func TestWorkspaceListWithNoLayoutIsEmptyNotAnError(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":null,"version":0}`))
	got, err := h.thrWorkspaceList(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestWorkspaceGet(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	for _, id := range []string{"hc:spa2", "spa2"} {
		w, err := h.WorkspaceGet(context.Background(), id)
		if err != nil || w.WorkspaceID != "hc:spa2" || w.Label != "Docs" {
			t.Errorf("WorkspaceGet(%q) = %+v, %v", id, w, err)
		}
	}
	_, err := h.WorkspaceGet(context.Background(), "hc:nope")
	if !herdrcli.Code(err, CodeWorkspaceGone) {
		t.Errorf("WorkspaceGet(unknown) = %v, want the workspace-gone class", err)
	}
	if _, err := h.WorkspaceGet(context.Background(), ""); !herdrcli.Code(err, CodeWorkspaceGone) {
		t.Errorf("WorkspaceGet(\"\") = %v, want the workspace-gone class", err)
	}
}

func TestPaneListIsLiveTerminalsAndFiltersBySpace(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	fake.OnRPC("terminal.list", thrList(
		thrTerm{addr: "t1", name: "main", cwd: "/w/a", app: "claude-code", status: "working"},
		thrTerm{addr: "t3", cwd: "/w/b"},
		thrTerm{addr: "t9", cwd: "/w/c", state: "finished"},
	))
	all, err := h.PaneList(context.Background(), "")
	if err != nil || len(all) != 2 {
		t.Fatalf("PaneList = %+v, %v", all, err)
	}
	if p := all[0]; p.PaneID != "hc:t1" || p.WorkspaceID != "hc:spa1" || p.Label != "main" || p.CWD != "/w/a" || p.AgentStatus != herdrcli.StatusWorking {
		t.Errorf("pane = %+v", p)
	}
	if p := all[1]; p.PaneID != "hc:t3" || p.WorkspaceID != "hc:spa2" || p.AgentStatus != herdrcli.StatusUnknown {
		t.Errorf("pane = %+v", p)
	}
	for _, ws := range []string{"hc:spa2", "spa2"} {
		in, err := h.PaneList(context.Background(), ws)
		if err != nil || len(in) != 1 || in[0].PaneID != "hc:t3" {
			t.Errorf("PaneList(%q) = %+v, %v", ws, in, err)
		}
	}
	if none, err := h.PaneList(context.Background(), "hc:spa-empty"); err != nil || len(none) != 0 {
		t.Errorf("PaneList(empty space) = %+v, %v", none, err)
	}
}

// ---- S2.10: the live set ----

const spacesDocJSON = `{"value":{"spaces":{
 "hc:vs-nightly":{"label":"Nightly","cwd":"/w/n","created":"2026-12-21T01:00:00Z"},
 "hc:vs-flow-a":{"label":"Flow A","cwd":"/w/f","created":"2026-12-21T02:00:00Z"},
 "not-virtual":{"label":"Odd"}}},"version":3}`

func spacesFake(t *testing.T, app, spaces herdrtest.Reply) *HC {
	t.Helper()
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", app).Contains(`"name":"herdr-app"`)
	fake.OnRPC("doc.get", spaces).Contains(`"name":"bermuda-spaces"`)
	return h
}

func TestLiveSpacesAreTheLayoutPlusTheVirtualSpaces(t *testing.T) {
	h := spacesFake(t, herdrtest.Result(appDocJSON), herdrtest.Result(spacesDocJSON))
	got, err := h.ThrLiveSpaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !got.CanClose {
		t.Error("both documents were read and the layout has spaces, but closing is not allowed")
	}
	if want := "hc:spa1,hc:spa2,hc:vs-flow-a,hc:vs-nightly"; strings.Join(got.IDs(), ",") != want {
		t.Errorf("live ids = %v, want %s (a key that is not a virtual id is ignored; order is stable)", got.IDs(), want)
	}
	if v := got.Virtual[1]; v.WorkspaceID != "hc:vs-nightly" || v.Label != "Nightly" {
		t.Errorf("virtual space = %+v", v)
	}
	if len(got.Real) != 2 || len(got.All()) != 4 {
		t.Errorf("real %d, all %d", len(got.Real), len(got.All()))
	}
}

// S2.10: closing needs herdr-app's document to have answered with a space. A
// layout with none is core without window state, not every space closed; virtual
// spaces alone do not make up for it.
func TestLiveSpacesCannotCloseWithoutARealSpace(t *testing.T) {
	h := spacesFake(t, herdrtest.Result(`{"value":null,"version":0}`), herdrtest.Result(spacesDocJSON))
	got, err := h.ThrLiveSpaces(context.Background())
	if err != nil || got.CanClose {
		t.Fatalf("empty layout: CanClose = %v, err %v", got.CanClose, err)
	}
	if len(got.Virtual) != 2 {
		t.Errorf("virtual spaces = %+v, want them still listed so their threads open", got.Virtual)
	}

	h = spacesFake(t, herdrtest.Result(`{"value":{"spaces":[]},"version":4}`), herdrtest.Result(spacesDocJSON))
	if got, err := h.ThrLiveSpaces(context.Background()); err != nil || got.CanClose {
		t.Fatalf("layout with an empty space list: CanClose = %v, err %v", got.CanClose, err)
	}
}

// A layout that cannot be read is an error, so the daemon skips the sweep.
func TestLiveSpacesFailWhenTheLayoutCannotBeRead(t *testing.T) {
	h := spacesFake(t, herdrtest.RPCError("unavailable", "core is restarting"), herdrtest.Result(spacesDocJSON))
	if _, err := h.ThrLiveSpaces(context.Background()); err == nil {
		t.Fatal("ThrLiveSpaces succeeded with no layout")
	}
	h = &HC{Bin: "/nonexistent/hc"}
	if _, err := h.ThrLiveSpaces(context.Background()); err == nil {
		t.Fatal("ThrLiveSpaces succeeded with no hc")
	}
}

// A virtual-space record that cannot be read leaves the live set incomplete:
// threads may be opened from it, never closed.
func TestLiveSpacesCannotCloseWhenTheVirtualRecordCannotBeRead(t *testing.T) {
	for name, reply := range map[string]herdrtest.Reply{
		"hc fails":     herdrtest.RPCError("unavailable", "core is restarting"),
		"not an array": herdrtest.Result(`{"value":{"spaces":[1,2]},"version":2}`),
	} {
		t.Run(name, func(t *testing.T) {
			h := spacesFake(t, herdrtest.Result(appDocJSON), reply)
			got, err := h.ThrLiveSpaces(context.Background())
			if err != nil {
				t.Fatalf("err = %v, want the real spaces back", err)
			}
			if got.CanClose || len(got.Real) != 2 || len(got.Virtual) != 0 {
				t.Errorf("got %+v", got)
			}
		})
	}
}

// A record nobody has written is no virtual spaces, and does not stop a close.
func TestLiveSpacesWithNoVirtualRecordCanStillClose(t *testing.T) {
	h := spacesFake(t, herdrtest.Result(appDocJSON), herdrtest.Result(`{"value":null,"version":0}`))
	got, err := h.ThrLiveSpaces(context.Background())
	if err != nil || !got.CanClose || len(got.Virtual) != 0 || len(got.Real) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// ---- S2.2/S2.3: the speaker's own space ----

func TestCurrentSpaceNamedByTheLayout(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t3", "", "")))
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	id, label, err := h.ThrCurrentSpace(context.Background(), "hc:t3")
	if err != nil || id != "hc:spa2" || label != "Docs" {
		t.Fatalf("= %q %q %v, want hc:spa2 Docs", id, label, err)
	}
}

func TestCurrentSpaceNamedByALabelAsksTheLayoutOrTheVirtualRecordForItsName(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t5", "", `"bermuda.space":"hc:spa2"`))).Contains(`"terminal":"t5"`)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t6", "", `"bermuda.space":"hc:vs-nightly"`))).Contains(`"terminal":"t6"`)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t8", "", `"bermuda.space":"hc:vs-gone"`))).Contains(`"terminal":"t8"`)
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON)).Contains(`"name":"herdr-app"`)
	fake.OnRPC("doc.get", herdrtest.Result(spacesDocJSON)).Contains(`"name":"bermuda-spaces"`)

	for term, want := range map[string][2]string{
		"t5": {"hc:spa2", "Docs"}, "t6": {"hc:vs-nightly", "Nightly"}, "t8": {"hc:vs-gone", ""},
	} {
		id, label, err := h.ThrCurrentSpace(context.Background(), term)
		if err != nil || id != want[0] || label != want[1] {
			t.Errorf("%s: = %q %q %v, want %q %q", term, id, label, err, want[0], want[1])
		}
	}
}

// The name is decoration: a layout that cannot be read costs the label, not the
// space.
func TestCurrentSpaceKeepsTheIDWhenTheNameCannotBeRead(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t5", "", `"bermuda.space":"hc:spa2"`)))
	fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "no layout"))
	id, label, err := h.ThrCurrentSpace(context.Background(), "hc:t5")
	if err != nil || id != "hc:spa2" || label != "" {
		t.Fatalf("= %q %q %v", id, label, err)
	}
}

func TestCurrentSpaceOfATerminalInNoSpaceIsNothingNotAnError(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t50", "", "")))
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	id, label, err := h.ThrCurrentSpace(context.Background(), "hc:t50")
	if err != nil || id != "" || label != "" {
		t.Fatalf("= %q %q %v", id, label, err)
	}
	// A terminal that does not exist is in no space either.
	fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal"))
	if id, _, err := h.ThrCurrentSpace(context.Background(), "hc:t51"); err != nil || id != "" {
		t.Fatalf("missing terminal: %q %v", id, err)
	}
}

func TestCurrentSpaceFollowsTheParentChain(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t30", "t3", ""))).Contains(`"terminal":"t30"`)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t3", "", ""))).Contains(`"terminal":"t3"}`)
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	id, label, err := h.ThrCurrentSpace(context.Background(), "hc:t30")
	if err != nil || id != "hc:spa2" || label != "Docs" {
		t.Fatalf("= %q %q %v, want the parent's space", id, label, err)
	}
}

// hc itself failing is an error, which the caller turns into "no space".
func TestCurrentSpaceReportsAnHCFailure(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.RPCError("unavailable", "core is restarting"))
	if _, _, err := h.ThrCurrentSpace(context.Background(), "hc:t1"); err == nil {
		t.Fatal("no error for a failing hc")
	}
}
