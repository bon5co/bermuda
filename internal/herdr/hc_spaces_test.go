package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// ---------------------------------------------------------------- test kit

const spcNoDoc = `{"value":null,"version":0}`

// spcDocAt is a bermuda-spaces document at a version, holding the given entries
// (id -> entry JSON).
func spcDocAt(version int, entries map[string]string) string {
	var parts []string
	for id, e := range entries {
		parts = append(parts, `"`+id+`":`+e)
	}
	return `{"value":{"spaces":{` + strings.Join(parts, ",") + `}},"version":` + strconv.Itoa(version) + "}"
}

func spcEntryJSON(label, cwd string) string {
	return `{"label":"` + label + `","cwd":"` + cwd + `","created":"2026-12-01T00:00:00Z"}`
}

// spcWritten decodes the last doc.set: the spaces object it wrote and the
// version it expected.
func spcWritten(t *testing.T, f *herdrtest.Fake) (spaces map[string]map[string]any, top map[string]json.RawMessage, version int64) {
	t.Helper()
	sets := f.RPC("doc.set")
	if len(sets) == 0 {
		t.Fatal("doc.set was not called")
	}
	last := sets[len(sets)-1]
	var name string
	if err := last.Param("name", &name); err != nil || name != SpacesDocName {
		t.Fatalf("doc.set wrote %q (%v), want %q", name, err, SpacesDocName)
	}
	var raw json.RawMessage
	if err := last.Param("value", &raw); err != nil {
		t.Fatal(err)
	}
	if err := last.Param("version", &version); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("doc %s: %v", raw, err)
	}
	if err := json.Unmarshal(top["spaces"], &spaces); err != nil {
		t.Fatalf("spaces %s: %v", top["spaces"], err)
	}
	return spaces, top, version
}

func spcTerm(addr, state string, labels map[string]string) string {
	m := map[string]any{"address": addr, "state": state, "cwd": "/w", "labels": labels, "status": nil}
	b, _ := json.Marshal(m)
	return string(b)
}

func spcTermList(terms ...string) herdrtest.Reply {
	return herdrtest.Result(`{"hidden_finished":0,"machines":[],"terminals":[` + strings.Join(terms, ",") + "]}")
}

// spcArgs is the argument list of the first CLI call with this first word.
func spcArgs(t *testing.T, f *herdrtest.Fake, first string) []string {
	t.Helper()
	calls := f.CLI(first)
	if len(calls) == 0 {
		t.Fatalf("no %q call; calls: %v", first, f.Calls())
	}
	return calls[0].Args
}

func spcNoShell(t *testing.T) { t.Setenv("SHELL", "/bin/zsh") }

// ------------------------------------------------------------ S4.1 create

// A new flow space: an entry keyed by the full id in bermuda-spaces, written
// against the version read, and an owned root terminal labelled with the space,
// started headless with nothing typed into a shell.
func TestWorkspaceCreateWritesTheEntryAndStartsAnOwnedRootTerminal(t *testing.T) {
	spcNoShell(t)
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(spcNoDoc))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":1}`))
	fake.OnCLI("run", herdrtest.Out(`{"address":"t9","state":"live"}`))

	ws, pane, err := h.WorkspaceCreate(context.Background(), "Flow: Nightly Report", "/w", map[string]string{"B": "2", "A": "1"})
	if err != nil {
		t.Fatal(err)
	}
	const id = "hc:vs-flow-nightly-report"
	if ws.WorkspaceID != id || ws.Label != "Flow: Nightly Report" {
		t.Errorf("workspace = %+v", ws)
	}
	if pane == nil || pane.PaneID != "hc:t9" || pane.TabID != "hc:t9" || pane.WorkspaceID != id || pane.CWD != "/w" {
		t.Errorf("root pane = %+v", pane)
	}
	spaces, _, version := spcWritten(t, fake)
	if version != 0 {
		t.Errorf("doc.set expected version %d, want the version read (0)", version)
	}
	e, ok := spaces[id]
	if !ok || len(spaces) != 1 || e["label"] != "Flow: Nightly Report" || e["cwd"] != "/w" {
		t.Fatalf("spaces = %v, want one entry keyed %s", spaces, id)
	}
	if _, err := time.Parse(time.RFC3339, e["created"].(string)); err != nil {
		t.Errorf("created %v is not RFC 3339", e["created"])
	}
	want := []string{"run", "--bg", "--outlive-parent", "--no-notify", "--cwd", "/w",
		"--label", "bermuda.space=" + id, "--label", "bermuda.owned=1", "--", "env", "A=1", "B=2", "/bin/zsh"}
	if got := spcArgs(t, fake, "run"); !reflect.DeepEqual(got, want) {
		t.Errorf("hc run args:\n got %q\nwant %q", got, want)
	}
	// Order: the entry first, so a terminal is never labelled with a space that
	// does not exist.
	kinds := runKinds(fake)
	if len(kinds) < 3 || kinds[len(kinds)-1] != "run" {
		t.Errorf("calls = %v, want the run last", kinds)
	}
}

func TestWorkspaceCreateWithNoEnvOrCwdAddsNeitherAndFallsBackToShSh(t *testing.T) {
	t.Setenv("SHELL", "relative/zsh") // not absolute: not trusted
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(spcNoDoc))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":1}`))
	fake.OnCLI("run", herdrtest.Out(`{"address":"t3"}`))
	if _, _, err := h.WorkspaceCreate(context.Background(), "x", "", nil); err != nil {
		t.Fatal(err)
	}
	want := []string{"run", "--bg", "--outlive-parent", "--no-notify",
		"--label", "bermuda.space=hc:vs-x", "--label", "bermuda.owned=1", "--", "/bin/sh"}
	if got := spcArgs(t, fake, "run"); !reflect.DeepEqual(got, want) {
		t.Errorf("hc run args:\n got %q\nwant %q", got, want)
	}
}

// Two runs of one flow are two spaces: a taken id gets the next free suffix,
// and nobody else's entry (or unknown field, or other key) is lost.
func TestWorkspaceCreateTakesTheNextFreeIDAndKeepsEverythingElse(t *testing.T) {
	spcNoShell(t)
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"note":"x","spaces":{
		"hc:vs-flow":{"label":"Flow","cwd":"/f","created":"2026-01-01T00:00:00Z","extra":[1,2]},
		"hc:vs-flow-2":{"label":"Flow","cwd":"/f","created":"2026-01-01T00:00:00Z"}}},"version":5}`))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":6}`))
	fake.OnCLI("run", herdrtest.Out(`{"address":"t4"}`))
	ws, _, err := h.WorkspaceCreate(context.Background(), "Flow", "/f", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ws.WorkspaceID != "hc:vs-flow-3" {
		t.Errorf("id = %s, want hc:vs-flow-3", ws.WorkspaceID)
	}
	spaces, top, version := spcWritten(t, fake)
	if version != 5 || len(spaces) != 3 || string(top["note"]) != `"x"` {
		t.Errorf("version %d, spaces %v, note %s", version, spaces, top["note"])
	}
	if _, ok := spaces["hc:vs-flow"]["extra"]; !ok {
		t.Errorf("the unknown field of an existing entry was lost: %v", spaces["hc:vs-flow"])
	}
}

func TestWorkspaceCreateSlugIsBounded(t *testing.T) {
	spcNoShell(t)
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(spcNoDoc))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":1}`))
	fake.OnCLI("run", herdrtest.Out(`{"address":"t4"}`))
	ws, _, err := h.WorkspaceCreate(context.Background(), strings.Repeat("abcd ", 30), "/f", nil)
	if err != nil {
		t.Fatal(err)
	}
	slug := strings.TrimPrefix(ws.WorkspaceID, VirtualSpacePrefix)
	if len(slug) == 0 || len(slug) > spcMaxSlug || strings.HasSuffix(slug, "-") {
		t.Errorf("slug %q (%d), want 1-%d chars with no trailing dash", slug, len(slug), spcMaxSlug)
	}
	if ws.Label != strings.TrimSpace(strings.Repeat("abcd ", 30)) {
		t.Errorf("the label must stay whole: %q", ws.Label)
	}
}

// A label with nothing sluggable still gets an id.
func TestWorkspaceCreateWithASymbolLabelStillGetsAnID(t *testing.T) {
	spcNoShell(t)
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(spcNoDoc))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":1}`))
	fake.OnCLI("run", herdrtest.Out(`{"address":"t4"}`))
	ws, _, err := h.WorkspaceCreate(context.Background(), "★★", "/f", nil)
	if err != nil || ws.WorkspaceID != "hc:vs-space" {
		t.Errorf("ws = %+v, err %v", ws, err)
	}
}

// A conflicting write is read again and the id recomputed against what the other
// writer left; the time stays the one first taken.
func TestWorkspaceCreateRetriesOnAVersionConflict(t *testing.T) {
	spcNoShell(t)
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Replies(
		herdrtest.Result(spcNoDoc),
		herdrtest.Result(spcDocAt(1, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/theirs")})),
	)...)
	fake.OnRPC("doc.set", herdrtest.Replies(herdrtest.RPCError("conflict", "stale"), herdrtest.Result(`{"version":2}`))...)
	fake.OnCLI("run", herdrtest.Out(`{"address":"t4"}`))
	ws, _, err := h.WorkspaceCreate(context.Background(), "Flow", "/mine", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ws.WorkspaceID != "hc:vs-flow-2" {
		t.Errorf("id = %s, want the id free in the document that won", ws.WorkspaceID)
	}
	sets := fake.RPC("doc.set")
	if len(sets) != 2 {
		t.Fatalf("doc.set called %d times, want 2", len(sets))
	}
	spaces, _, version := spcWritten(t, fake)
	if version != 1 || len(spaces) != 2 {
		t.Errorf("final write: version %d, spaces %v", version, spaces)
	}
}

// The root terminal is cosmetic: the space exists whether or not it could be
// started, and the caller gets no pane to reap.
func TestWorkspaceCreateKeepsTheSpaceWhenTheRootTerminalFails(t *testing.T) {
	spcNoShell(t)
	for name, reply := range map[string]herdrtest.Reply{
		"hc run fails":    herdrtest.CLIError("usage", "bad cwd"),
		"no address":      herdrtest.Out(`{"state":"live"}`),
		"output not JSON": herdrtest.Out("started"),
		"empty output":    herdrtest.Out(""),
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("doc.get", herdrtest.Result(spcNoDoc))
			fake.OnRPC("doc.set", herdrtest.Result(`{"version":1}`))
			fake.OnCLI("run", reply)
			ws, pane, err := h.WorkspaceCreate(context.Background(), "Flow", "/w", nil)
			if err != nil || ws == nil || ws.WorkspaceID != "hc:vs-flow" {
				t.Fatalf("ws = %+v, err %v: the space must survive", ws, err)
			}
			if pane != nil {
				t.Errorf("pane = %+v, want nil", pane)
			}
		})
	}
}

func TestWorkspaceCreateRefusalsTouchNothing(t *testing.T) {
	spcNoShell(t)
	t.Run("empty label", func(t *testing.T) {
		for _, l := range []string{"", "  \t"} {
			h, fake := fastHC(t)
			if _, _, err := h.WorkspaceCreate(context.Background(), l, "/w", nil); err == nil {
				t.Errorf("label %q: want an error", l)
			}
			if n := len(fake.Calls()); n != 0 {
				t.Errorf("label %q: %d hc calls, want none", l, n)
			}
		}
	})
	t.Run("document unreadable", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "core restarting"))
		ws, pane, err := h.WorkspaceCreate(context.Background(), "Flow", "/w", nil)
		if err == nil || ws != nil || pane != nil || !strings.Contains(err.Error(), "create workspace") {
			t.Errorf("ws %v pane %v err %v", ws, pane, err)
		}
		if len(fake.RPC("doc.set")) != 0 || len(fake.CLI("run")) != 0 {
			t.Error("nothing may be written or started when the document cannot be read")
		}
	})
	t.Run("document is not an object", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("doc.get", herdrtest.Result(`{"value":[1,2],"version":1}`))
		if _, _, err := h.WorkspaceCreate(context.Background(), "Flow", "/w", nil); err == nil {
			t.Error("want an error")
		}
		if len(fake.RPC("doc.set")) != 0 {
			t.Error("a document of another shape must not be overwritten")
		}
	})
	t.Run("spaces is not an object", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"spaces":[1]},"version":1}`))
		if _, _, err := h.WorkspaceCreate(context.Background(), "Flow", "/w", nil); err == nil {
			t.Error("want an error")
		}
		if len(fake.RPC("doc.set")) != 0 {
			t.Error("a document of another shape must not be overwritten")
		}
	})
}

// ------------------------------------------------- S4.2 get / list / rename

func TestSpcWorkspaceGetReadsTheLabelFromTheDocument(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(spcDocAt(2, map[string]string{"hc:vs-flow": spcEntryJSON("Flow nightly", "/w")})))
	ws, err := h.WorkspaceGet(context.Background(), "hc:vs-flow")
	if err != nil || ws.WorkspaceID != "hc:vs-flow" || ws.Label != "Flow nightly" {
		t.Fatalf("ws = %+v, err %v", ws, err)
	}
	var name string
	if err := fake.RPC("doc.get")[0].Param("name", &name); err != nil || name != SpacesDocName {
		t.Errorf("read %q, want %q", name, SpacesDocName)
	}
}

func TestSpcWorkspaceGetOfAnUnknownIDIsTheNoSuchWorkspaceClass(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(spcDocAt(2, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/w")})))
	ws, err := h.WorkspaceGet(context.Background(), "hc:vs-other")
	if ws != nil || !herdrcli.Code(err, CodeWorkspaceGone) {
		t.Errorf("ws %v, err %v, want the %s class", ws, err, CodeWorkspaceGone)
	}
	// An empty document knows no space either.
	h2, fake2 := fastHC(t)
	fake2.OnRPC("doc.get", herdrtest.Result(spcNoDoc))
	if _, err := h2.WorkspaceGet(context.Background(), "hc:vs-flow"); !herdrcli.Code(err, CodeWorkspaceGone) {
		t.Errorf("empty document: err %v", err)
	}
}

// Not being able to read the document is not the same as the space being gone:
// the caller would open a second room for the run.
func TestSpcWorkspaceGetWhenTheCoreFailsIsNotTheGoneClass(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "restarting"))
	_, err := h.WorkspaceGet(context.Background(), "hc:vs-flow")
	if err == nil || herdrcli.Code(err, CodeWorkspaceGone) {
		t.Errorf("err = %v, want a plain failure", err)
	}
}

func TestSpcWorkspaceGetOfAnIDThatIsNotVirtualAsksNothing(t *testing.T) {
	h, fake := fastHC(t)
	if _, err := h.spcWorkspaceGet(context.Background(), "hc:spa1"); !herdrcli.Code(err, CodeWorkspaceGone) {
		t.Errorf("err = %v", err)
	}
	if n := len(fake.Calls()); n != 0 {
		t.Errorf("%d hc calls", n)
	}
}

func TestSpcWorkspaceListIsSortedAndSkipsKeysThatAreNotSpaces(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(spcDocAt(3, map[string]string{
		"hc:vs-b":   spcEntryJSON("B", "/b"),
		"hc:vs-a":   spcEntryJSON("A label", "/a"),
		"hc:spa1":   spcEntryJSON("a real space id, not ours", "/x"),
		"junk":      `{"label":"junk"}`,
		"hc:vs-nol": `{"cwd":"/n"}`,
	})))
	got, err := h.spcWorkspaceList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []herdrcli.Workspace{{WorkspaceID: "hc:vs-a", Label: "A label"}, {WorkspaceID: "hc:vs-b", Label: "B"}, {WorkspaceID: "hc:vs-nol"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("list = %+v\nwant %+v", got, want)
	}
}

func TestSpcWorkspaceListEmptyAndFailing(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(spcNoDoc))
	got, err := h.spcWorkspaceList(context.Background())
	if err != nil || len(got) != 0 {
		t.Errorf("empty document: %v, %v", got, err)
	}
	h2, fake2 := fastHC(t)
	fake2.OnRPC("doc.get", herdrtest.RPCError("unavailable", "x"))
	if _, err := h2.spcWorkspaceList(context.Background()); err == nil {
		t.Error("a failing document read must be the call's error")
	}
	h3, fake3 := fastHC(t)
	fake3.OnRPC("doc.get", herdrtest.Result(`{"value":"nope","version":1}`))
	if _, err := h3.spcWorkspaceList(context.Background()); err == nil {
		t.Error("a document of another shape must be an error, not an empty list")
	}
}

// WorkspaceList (hc.go) merges the real spaces with ours: both halves are live.
func TestWorkspaceListIncludesVirtualSpacesFromTheDocument(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"spaces":[{"id":"spa1","name":"Docs","folder":"/d","tabs":[]}]},"version":1}`)).Contains(`"name":"herdr-app"`)
	fake.OnRPC("doc.get", herdrtest.Result(spcDocAt(1, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/f")}))).Contains(`"name":"bermuda-spaces"`)
	got, err := h.WorkspaceList(context.Background())
	if err != nil || len(got) != 2 || got[0].WorkspaceID != "hc:spa1" || got[1].WorkspaceID != "hc:vs-flow" || got[1].Label != "Flow" {
		t.Errorf("list = %+v, %v", got, err)
	}
}

func TestWorkspaceRenameChangesOnlyTheLabel(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"spaces":{
		"hc:vs-flow":{"label":"Flow","cwd":"/f","created":"2026-01-01T00:00:00Z","extra":{"a":1}},
		"hc:vs-other":{"label":"Other","cwd":"/o","created":"2026-01-02T00:00:00Z"}}},"version":9}`))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":10}`))
	if err := h.WorkspaceRename(context.Background(), "hc:vs-flow", "  parked verify: Flow  "); err != nil {
		t.Fatal(err)
	}
	spaces, _, version := spcWritten(t, fake)
	if version != 9 {
		t.Errorf("version %d, want 9", version)
	}
	e := spaces["hc:vs-flow"]
	if e["label"] != "parked verify: Flow" || e["cwd"] != "/f" || e["created"] != "2026-01-01T00:00:00Z" {
		t.Errorf("entry = %v", e)
	}
	if _, ok := e["extra"]; !ok {
		t.Errorf("the unknown field was dropped: %v", e)
	}
	if spaces["hc:vs-other"]["label"] != "Other" {
		t.Errorf("another space was touched: %v", spaces["hc:vs-other"])
	}
}

func TestWorkspaceRenameRefusalsAndRetry(t *testing.T) {
	t.Run("unknown space is the gone class and writes nothing", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("doc.get", herdrtest.Result(spcDocAt(1, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/f")})))
		if err := h.WorkspaceRename(context.Background(), "hc:vs-nope", "x"); !herdrcli.Code(err, CodeWorkspaceGone) {
			t.Errorf("err = %v", err)
		}
		if len(fake.RPC("doc.set")) != 0 {
			t.Error("doc.set called for a space that is not there")
		}
	})
	t.Run("empty label", func(t *testing.T) {
		h, fake := fastHC(t)
		if err := h.WorkspaceRename(context.Background(), "hc:vs-flow", " "); err == nil {
			t.Error("want an error")
		}
		if len(fake.Calls()) != 0 {
			t.Error("hc must not be asked")
		}
	})
	t.Run("not a virtual id", func(t *testing.T) {
		h, fake := fastHC(t)
		if err := h.WorkspaceRename(context.Background(), "hc:spa1", "x"); !herdrcli.Code(err, CodeWorkspaceGone) {
			t.Errorf("err = %v", err)
		}
		if len(fake.Calls()) != 0 {
			t.Error("hc must not be asked")
		}
	})
	t.Run("version conflict is retried against the new document", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("doc.get", herdrtest.Replies(
			herdrtest.Result(spcDocAt(1, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/f")})),
			herdrtest.Result(spcDocAt(2, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/f"), "hc:vs-new": spcEntryJSON("New", "/n")})),
		)...)
		fake.OnRPC("doc.set", herdrtest.Replies(herdrtest.RPCError("conflict", "stale"), herdrtest.Result(`{"version":3}`))...)
		if err := h.WorkspaceRename(context.Background(), "hc:vs-flow", "renamed"); err != nil {
			t.Fatal(err)
		}
		spaces, _, version := spcWritten(t, fake)
		if version != 2 || len(spaces) != 2 || spaces["hc:vs-flow"]["label"] != "renamed" {
			t.Errorf("version %d, spaces %v: the winner's new space must survive", version, spaces)
		}
	})
	t.Run("a failing core is an error", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "x"))
		if err := h.WorkspaceRename(context.Background(), "hc:vs-flow", "x"); err == nil || herdrcli.Code(err, CodeWorkspaceGone) {
			t.Errorf("err = %v", err)
		}
	})
}

// ------------------------------------------------------------- S4.2 close

// Close kills and removes every terminal bermuda started in the space, leaves
// every other one alone, and then deletes the entry.
func TestWorkspaceCloseRemovesOwnedTerminalsAndTheEntry(t *testing.T) {
	h, fake := fastHC(t)
	space := map[string]string{"bermuda.space": "hc:vs-flow"}
	with := func(k, v string) map[string]string { return map[string]string{"bermuda.space": "hc:vs-flow", k: v} }
	fake.OnRPC("terminal.list", spcTermList(
		spcTerm("t1", "live", with("bermuda.run", "r1")),     // a job run
		spcTerm("t2", "live", with("bermuda.owned", "1")),    // root / evidence tab
		spcTerm("t3", "finished", with("bermuda.run", "r0")), // already ended: removed, not killed
		spcTerm("t4", "live", space),                         // someone else's terminal that names the space
	))
	fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(spcTerm("t1", "live", with("bermuda.run", "r1"))),
		herdrtest.Result(spcTerm("t2", "live", with("bermuda.owned", "1"))),
		herdrtest.Result(spcTerm("t3", "finished", with("bermuda.run", "r0"))),
	)...).Contains("t")
	fake.OnCLI("kill", herdrtest.Out("{}"))
	fake.OnCLI("rm", herdrtest.Out("{}"))
	fake.OnRPC("doc.get", herdrtest.Result(spcDocAt(4, map[string]string{
		"hc:vs-flow": spcEntryJSON("Flow", "/f"), "hc:vs-keep": spcEntryJSON("Keep", "/k")})))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":5}`))

	if err := h.WorkspaceClose(context.Background(), "hc:vs-flow"); err != nil {
		t.Fatal(err)
	}
	var kills, rms []string
	for _, c := range fake.CLI("kill") {
		kills = append(kills, c.Args[1])
	}
	for _, c := range fake.CLI("rm") {
		rms = append(rms, c.Args[1])
	}
	if !reflect.DeepEqual(kills, []string{"t1", "t2"}) {
		t.Errorf("killed %v, want the two live owned terminals only", kills)
	}
	if !reflect.DeepEqual(rms, []string{"t1", "t2", "t3"}) {
		t.Errorf("removed %v, want the three owned terminals, live or finished", rms)
	}
	var labels map[string]string
	if err := fake.RPC("terminal.list")[0].Param("labels", &labels); err != nil || labels["bermuda.space"] != "hc:vs-flow" {
		t.Errorf("listing labels = %v (%v)", labels, err)
	}
	var all bool
	if err := fake.RPC("terminal.list")[0].Param("all", &all); err != nil || !all {
		t.Errorf("the listing must include finished terminals: all=%v (%v)", all, err)
	}
	spaces, _, version := spcWritten(t, fake)
	if _, ok := spaces["hc:vs-flow"]; ok || len(spaces) != 1 || version != 4 {
		t.Errorf("after close: spaces %v, version %d: want only hc:vs-keep, written against 4", spaces, version)
	}
}

// A terminal that would not die leaves the entry in place, so the close can be
// repeated; the others still get theirs.
func TestWorkspaceCloseKeepsTheEntryWhenATerminalWillNotGo(t *testing.T) {
	// The closer's own terminal is closed last (R15), so the terminal this test is
	// run from must not be one of the fake ones.
	t.Setenv("HC_TERMINAL_ID", "")
	h, fake := fastHC(t)
	lab := map[string]string{"bermuda.space": "hc:vs-flow", "bermuda.owned": "1"}
	fake.OnRPC("terminal.list", spcTermList(spcTerm("t1", "live", lab), spcTerm("t2", "live", lab)))
	fake.OnRPC("terminal.get", herdrtest.Result(spcTerm("t1", "live", lab))).Contains("t1")
	fake.OnRPC("terminal.get", herdrtest.Result(spcTerm("t2", "live", lab))).Contains("t2")
	fake.OnCLI("kill t1", herdrtest.CLIError("unavailable", "busy"))
	fake.OnCLI("kill t2", herdrtest.Out("{}"))
	fake.OnCLI("rm", herdrtest.Out("{}"))
	err := h.WorkspaceClose(context.Background(), "hc:vs-flow")
	if err == nil || !strings.Contains(err.Error(), "hc:t1") {
		t.Fatalf("err = %v, want the failing terminal named", err)
	}
	if len(fake.CLI("kill t2")) != 1 {
		t.Error("t2 must still be killed after t1 failed")
	}
	if len(fake.RPC("doc.set")) != 0 {
		t.Error("the entry was deleted although a terminal is still there")
	}
}

// Whatever the entry says, a close sweeps the terminals labelled with the space;
// a space with no entry then reports as gone.
func TestWorkspaceCloseOfAnUnknownSpaceSweepsThenReportsGone(t *testing.T) {
	h, fake := fastHC(t)
	lab := map[string]string{"bermuda.space": "hc:vs-flow", "bermuda.owned": "1"}
	fake.OnRPC("terminal.list", spcTermList(spcTerm("t1", "live", lab)))
	fake.OnRPC("terminal.get", herdrtest.Result(spcTerm("t1", "live", lab)))
	fake.OnCLI("kill", herdrtest.Out("{}"))
	fake.OnCLI("rm", herdrtest.Out("{}"))
	fake.OnRPC("doc.get", herdrtest.Result(spcNoDoc))
	err := h.WorkspaceClose(context.Background(), "hc:vs-flow")
	if !herdrcli.Code(err, CodeWorkspaceGone) {
		t.Errorf("err = %v, want the gone class", err)
	}
	if len(fake.CLI("kill")) != 1 || len(fake.CLI("rm")) != 1 {
		t.Error("the stray terminal was not removed")
	}
	if len(fake.RPC("doc.set")) != 0 {
		t.Error("nothing to write")
	}
}

func TestWorkspaceCloseRefusalsAndFailures(t *testing.T) {
	t.Run("not virtual", func(t *testing.T) {
		h, fake := fastHC(t)
		if err := h.WorkspaceClose(context.Background(), "hc:spa1"); !herdrcli.Code(err, CodeWorkspaceGone) {
			t.Errorf("err = %v", err)
		}
		if len(fake.Calls()) != 0 {
			t.Error("a real herdr-app space must never be closed from here")
		}
	})
	t.Run("listing fails", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "x"))
		if err := h.WorkspaceClose(context.Background(), "hc:vs-flow"); err == nil {
			t.Error("want an error")
		}
		if len(fake.RPC("doc.set")) != 0 || len(fake.CLI("kill")) != 0 {
			t.Error("nothing may be changed when the terminals could not be listed")
		}
	})
	t.Run("an empty space just loses its entry", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("terminal.list", spcTermList())
		fake.OnRPC("doc.get", herdrtest.Result(spcDocAt(1, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/f")})))
		fake.OnRPC("doc.set", herdrtest.Result(`{"version":2}`))
		if err := h.WorkspaceClose(context.Background(), "hc:vs-flow"); err != nil {
			t.Fatal(err)
		}
		spaces, _, _ := spcWritten(t, fake)
		if len(spaces) != 0 {
			t.Errorf("spaces = %v, want none left", spaces)
		}
	})
}

// ------------------------------------------------------------- S4.1a tabs

func TestTabCreateStartsAnOwnedTerminalInTheSpace(t *testing.T) {
	spcNoShell(t)
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(spcDocAt(1, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/f")})))
	fake.OnCLI("run", herdrtest.Out(`{"address":"t12"}`))
	pane, err := h.TabCreate(context.Background(), "hc:vs-flow", "parked: verify (timeout)", "/runs/r1",
		map[string]string{"BERMUDA_RUN_ID": "r1", "BERMUDA_RUN_DIR": "/runs/r1"})
	if err != nil {
		t.Fatal(err)
	}
	if pane.PaneID != "hc:t12" || pane.TabID != "hc:t12" || pane.WorkspaceID != "hc:vs-flow" || pane.CWD != "/runs/r1" || pane.Label != "parked: verify (timeout)" {
		t.Errorf("pane = %+v", pane)
	}
	want := []string{"run", "--bg", "--outlive-parent", "--no-notify", "--cwd", "/runs/r1",
		"--label", "bermuda.space=hc:vs-flow", "--label", "bermuda.owned=1", "--label", "bermuda.title=parked: verify (timeout)",
		"--", "env", "BERMUDA_RUN_DIR=/runs/r1", "BERMUDA_RUN_ID=r1", "/bin/zsh"}
	if got := spcArgs(t, fake, "run"); !reflect.DeepEqual(got, want) {
		t.Errorf("hc run args:\n got %q\nwant %q", got, want)
	}
}

func TestTabCreateRefusals(t *testing.T) {
	spcNoShell(t)
	t.Run("a space the document does not hold", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("doc.get", herdrtest.Result(spcNoDoc))
		_, err := h.TabCreate(context.Background(), "hc:vs-gone", "x", "/", nil)
		if !herdrcli.Code(err, CodeWorkspaceGone) || !strings.Contains(err.Error(), "create tab") {
			t.Errorf("err = %v, want create tab: + the gone class", err)
		}
		if len(fake.CLI("run")) != 0 {
			t.Error("a terminal was started in a space that does not exist")
		}
	})
	for _, id := range []string{"", "hc:spa1", "w1R"} {
		t.Run("not virtual: "+id, func(t *testing.T) {
			h, fake := fastHC(t)
			if _, err := h.TabCreate(context.Background(), id, "x", "/", nil); err == nil {
				t.Error("want an error")
			}
			if len(fake.Calls()) != 0 {
				t.Error("hc must not be asked")
			}
		})
	}
	t.Run("hc run fails", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("doc.get", herdrtest.Result(spcDocAt(1, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/f")})))
		fake.OnCLI("run", herdrtest.CLIError("usage", "no such directory"))
		pane, err := h.TabCreate(context.Background(), "hc:vs-flow", "x", "/nope", nil)
		if err == nil || pane != nil || !strings.Contains(err.Error(), "create tab") || !strings.Contains(err.Error(), "no such directory") {
			t.Errorf("pane %v err %v", pane, err)
		}
	})
	t.Run("no address in the answer", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("doc.get", herdrtest.Result(spcDocAt(1, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/f")})))
		fake.OnCLI("run", herdrtest.Out("ok"))
		if pane, err := h.TabCreate(context.Background(), "hc:vs-flow", "x", "/", nil); err == nil || pane != nil {
			t.Errorf("pane %v err %v: a terminal that cannot be addressed could never be closed", pane, err)
		}
	})
}

// ---------------------------------------------------------- S4.1a pane list

func TestSpcPaneListListsTheLiveTerminalsLabelledWithTheSpace(t *testing.T) {
	h, fake := fastHC(t)
	st := func(addr, state string, labels map[string]string, name, agentState string) string {
		m := map[string]any{"address": addr, "state": state, "cwd": "/w/" + addr, "labels": labels, "name": name}
		if agentState != "" {
			m["status"] = map[string]string{"app": "claude-code", "state": agentState}
		}
		b, _ := json.Marshal(m)
		return string(b)
	}
	lab := map[string]string{"bermuda.space": "hc:vs-flow"}
	titled := map[string]string{"bermuda.space": "hc:vs-flow", "bermuda.title": "parked: verify"}
	fake.OnRPC("terminal.list", spcTermList(
		st("t1", "live", lab, "bm-step", "working"),
		st("t2", "live", titled, "", ""),
		st("t3", "finished", lab, "bm-old", "done"),
	))
	got, err := h.PaneList(context.Background(), "hc:vs-flow")
	if err != nil {
		t.Fatal(err)
	}
	want := []herdrcli.Pane{
		{PaneID: "hc:t1", TabID: "hc:t1", WorkspaceID: "hc:vs-flow", AgentStatus: herdrcli.StatusWorking, CWD: "/w/t1", Label: "bm-step"},
		{PaneID: "hc:t2", TabID: "hc:t2", WorkspaceID: "hc:vs-flow", AgentStatus: herdrcli.StatusUnknown, CWD: "/w/t2", Label: "parked: verify"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("panes = %+v\nwant %+v", got, want)
	}
	var labels map[string]string
	if err := fake.RPC("terminal.list")[0].Param("labels", &labels); err != nil || !reflect.DeepEqual(labels, lab) {
		t.Errorf("filter = %v (%v)", labels, err)
	}
}

func TestSpcPaneListFailureIsAnError(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "x"))
	if _, err := h.PaneList(context.Background(), "hc:vs-flow"); err == nil {
		t.Error("want an error")
	}
}

// ----------------------------------------------------------- S4.6 tab rename

const spcLayout = `{"value":{"spaces":[
 {"id":"spa1","name":"Work","folder":"/w","tabs":[
   {"id":"tb1","name":"","root":{"id":"r1","type":"block","content":{"terminal":"t1"}}},
   {"id":"tb2","name":"two","root":{"id":"r2","type":"row","children":[
      {"id":"b1","type":"block","content":{"terminal":"t2"}},
      {"id":"b2","type":"block","content":{"terminal":"t3"}}]}}]}]},"version":5}`

func TestSpcTabOfFindsTheTabAndItsTerminals(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(spcLayout))
	tab, ok, err := h.SpcTabOf(context.Background(), "hc:t3")
	if err != nil || !ok {
		t.Fatalf("ok %v err %v", ok, err)
	}
	want := SpcTab{SpaceID: "hc:spa1", SpaceName: "Work", ID: "tb2", Name: "two", Terminals: []string{"t2", "t3"}}
	if !reflect.DeepEqual(tab, want) {
		t.Errorf("tab = %+v\nwant %+v", tab, want)
	}
	if _, ok, err := h.SpcTabOf(context.Background(), "t9"); ok || err != nil {
		t.Errorf("a terminal in no tab: ok %v err %v", ok, err)
	}
	var name string
	if err := fake.RPC("doc.get")[0].Param("name", &name); err != nil || name != AppDocName {
		t.Errorf("read %q, want %q", name, AppDocName)
	}
}

func TestSpcTabOfCoreFailureIsAnError(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "x"))
	if _, ok, err := h.SpcTabOf(context.Background(), "t1"); ok || err == nil {
		t.Errorf("ok %v err %v", ok, err)
	}
}

func spcAppHC(t *testing.T, layout herdrtest.Reply, app herdrtest.Reply) (*HC, *herdrtest.Fake, *herdrtest.Fake) {
	t.Helper()
	h, fake := fastHC(t)
	appFake := herdrtest.NewHerdrApp(t)
	h.AppBin = appFake.Bin()
	fake.OnRPC("doc.get", layout)
	appFake.OnCLI("do", app)
	return h, fake, appFake
}

func TestTabRenameRenamesTheTabHoldingTheTerminalThroughHerdrApp(t *testing.T) {
	h, _, app := spcAppHC(t, herdrtest.Result(spcLayout), herdrtest.Out("{}"))
	if err := h.TabRename(context.Background(), "hc:t1", "Bermuda TUI"); err != nil {
		t.Fatal(err)
	}
	calls := app.CLI("do")
	if len(calls) != 1 || len(calls[0].Args) != 3 || calls[0].Args[1] != "tab.rename" {
		t.Fatalf("herdr-app calls = %v", app.Calls())
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(calls[0].Args[2]), &got); err != nil || !reflect.DeepEqual(got, map[string]string{"id": "tb1", "name": "Bermuda TUI"}) {
		t.Errorf("params = %s (%v)", calls[0].Args[2], err)
	}
}

func TestTabRenameWithNoWindowIsTheNoWindowKind(t *testing.T) {
	h, _, _ := spcAppHC(t, herdrtest.Result(spcLayout),
		herdrtest.Fail(1, "herdr-app: no Herdr window at /x/herdr-app.sock: Connection refused (os error 61)"))
	err := h.TabRename(context.Background(), "hc:t1", "x")
	if err == nil || !IsKind(err, "no_window") {
		t.Errorf("err = %v, want kind no_window", err)
	}
}

func TestTabRenameRefusals(t *testing.T) {
	t.Run("terminal in no tab", func(t *testing.T) {
		h, _, app := spcAppHC(t, herdrtest.Result(spcLayout), herdrtest.Out("{}"))
		if err := h.TabRename(context.Background(), "hc:t99", "x"); err == nil {
			t.Error("want an error")
		}
		if len(app.Calls()) != 0 {
			t.Error("herdr-app was asked to rename a tab nobody found")
		}
	})
	t.Run("no id", func(t *testing.T) {
		h, fake, _ := spcAppHC(t, herdrtest.Result(spcLayout), herdrtest.Out("{}"))
		if err := h.TabRename(context.Background(), "hc:", "x"); err == nil {
			t.Error("want an error")
		}
		if len(fake.Calls()) != 0 {
			t.Error("hc must not be asked")
		}
	})
	t.Run("layout unreadable", func(t *testing.T) {
		h, _, app := spcAppHC(t, herdrtest.RPCError("unavailable", "x"), herdrtest.Out("{}"))
		if err := h.TabRename(context.Background(), "hc:t1", "x"); err == nil {
			t.Error("want an error")
		}
		if len(app.Calls()) != 0 {
			t.Error("herdr-app was asked without a tab id")
		}
	})
}

// ---------------------------------------------------- S4.5 / R5 run terminal

func TestSpcRunTerminalByAddressLiveOrFinished(t *testing.T) {
	for _, state := range []string{"live", "finished"} {
		h, fake := fastHC(t)
		fake.OnRPC("terminal.get", herdrtest.Result(spcTerm("t7", state, map[string]string{"bermuda.run": "r1"})))
		term, found, err := h.SpcRunTerminal(context.Background(), "hc:t7", "r1", "bm-a")
		if err != nil || !found || term.Address != "t7" || term.State != state {
			t.Errorf("%s: %+v found %v err %v", state, term, found, err)
		}
		if len(fake.RPC("terminal.list")) != 0 {
			t.Errorf("%s: the label lookup is the fallback, not the first step", state)
		}
		var target string
		if err := fake.RPC("terminal.get")[0].Param("terminal", &target); err != nil || target != "t7" {
			t.Errorf("asked for %q (%v), want the bare address", target, err)
		}
	}
}

func TestSpcRunTerminalFallsBackToTheAgentLabel(t *testing.T) {
	lab := func(run string) map[string]string {
		return map[string]string{"bermuda.agent": "bm-a", "bermuda.run": run}
	}
	t.Run("prefers live, then the higher address, and never another run's", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal t5"))
		fake.OnRPC("terminal.list", spcTermList(
			spcTerm("t4", "finished", lab("r1")),
			spcTerm("t9", "finished", lab("r1")),
			spcTerm("t12", "live", lab("r2")), // a later run of the same persistent agent
			spcTerm("t6", "live", lab("r1")),
			spcTerm("t7", "live", lab("r1")),
		))
		term, found, err := h.SpcRunTerminal(context.Background(), "hc:t5", "r1", "bm-a")
		if err != nil || !found || term.Address != "t7" {
			t.Fatalf("term %+v found %v err %v, want t7 (live, highest, this run's)", term, found, err)
		}
		var labels map[string]string
		var all bool
		c := fake.RPC("terminal.list")[0]
		if err := c.Param("labels", &labels); err != nil || labels["bermuda.agent"] != "bm-a" {
			t.Errorf("filter = %v (%v)", labels, err)
		}
		if err := c.Param("all", &all); err != nil || !all {
			t.Errorf("the lookup must include finished terminals (%v)", err)
		}
	})
	t.Run("address order is base 36, not text order", func(t *testing.T) {
		for _, tc := range [][2]string{{"t9", "t10"}, {"tz", "t10"}, {"t9", "ta"}, {"t1z", "t20"}} {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.list", spcTermList(spcTerm(tc[1], "finished", lab("r1")), spcTerm(tc[0], "finished", lab("r1"))))
			term, found, err := h.SpcRunTerminal(context.Background(), "", "r1", "bm-a")
			if err != nil || !found || term.Address != tc[1] {
				t.Errorf("%v: term %+v found %v err %v, want %s", tc, term, found, err, tc[1])
			}
		}
	})
	t.Run("an unlabelled run id matches any run", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("terminal.list", spcTermList(spcTerm("t3", "live", map[string]string{"bermuda.agent": "bm-a"})))
		if term, found, _ := h.SpcRunTerminal(context.Background(), "", "r1", "bm-a"); !found || term.Address != "t3" {
			t.Errorf("term %+v found %v", term, found)
		}
	})
	t.Run("nothing found is not an error", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "x"))
		fake.OnRPC("terminal.list", spcTermList(spcTerm("t12", "live", lab("r2"))))
		if _, found, err := h.SpcRunTerminal(context.Background(), "hc:t5", "r1", "bm-a"); found || err != nil {
			t.Errorf("found %v err %v", found, err)
		}
	})
	t.Run("no name to fall back on", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "x"))
		if _, found, err := h.SpcRunTerminal(context.Background(), "hc:t5", "r1", " "); found || err != nil {
			t.Errorf("found %v err %v", found, err)
		}
		if len(fake.RPC("terminal.list")) != 0 {
			t.Error("a listing with no label to filter on would match everything")
		}
	})
}

// Failing to ask is never "gone".
func TestSpcRunTerminalFailuresToAskAreErrors(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.RPCError("unavailable", "core restarting"))
	if _, found, err := h.SpcRunTerminal(context.Background(), "hc:t5", "r1", "bm-a"); found || err == nil || IsNotFound(err) {
		t.Errorf("get failure: found %v err %v", found, err)
	}
	h2, fake2 := fastHC(t)
	fake2.OnRPC("terminal.get", herdrtest.RPCError("not_found", "x"))
	fake2.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "x"))
	if _, found, err := h2.SpcRunTerminal(context.Background(), "hc:t5", "r1", "bm-a"); found || err == nil {
		t.Errorf("list failure: found %v err %v", found, err)
	}
}

var _ = errors.Is
