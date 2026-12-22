package herdr

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

const t7JSON = `{"address":"t7","name":"bm-nightly-r1","cwd":"/work","state":"live","turn":2,"parent":"t1",
 "labels":{"bermuda.run":"r1","bermuda.name":"ada"},"status":{"app":"claude-code","state":"working"},
 "foreground":{"name":"claude","cwd":"/work","argv":["claude"]},"exit_code":null,"reason":null}`

func TestListTerminalsFiltersByLabelsAndReadsFacts(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(`{"hidden_finished":0,"machines":[],"terminals":[`+t7JSON+`,
	  {"address":"t8","name":null,"state":"finished","parent":null,"labels":{},"status":null,"turn":0}]}`))

	terms, err := h.ListTerminals(context.Background(), ListOpts{Labels: map[string]string{"bermuda.run": "r1"}})
	if err != nil || len(terms) != 2 {
		t.Fatalf("ListTerminals = %+v, %v", terms, err)
	}
	a := terms[0]
	if a.Address != "t7" || a.Name != "bm-nightly-r1" || a.CWD != "/work" || a.Turn != 2 || a.Parent != "t1" ||
		!a.Live() || a.Label("bermuda.name") != "ada" || a.ID() != "hc:t7" ||
		a.Status == nil || a.Status.App != "claude-code" || a.Status.State != "working" ||
		a.Foreground == nil || a.Foreground.Name != "claude" {
		t.Errorf("terminal = %+v", a)
	}
	b := terms[1]
	if b.Name != "" || b.Parent != "" || b.Status != nil || b.Live() {
		t.Errorf("a finished terminal with nulls = %+v", b)
	}
	var labels map[string]string
	if err := fake.RPC("terminal.list")[0].Param("labels", &labels); err != nil || labels["bermuda.run"] != "r1" {
		t.Errorf("labels param = %v, %v", labels, err)
	}
}

func TestListTerminalsAllAndNoFilter(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(`{"terminals":[]}`))
	if _, err := h.ListTerminals(context.Background(), ListOpts{All: true}); err != nil {
		t.Fatal(err)
	}
	p := fake.RPC("terminal.list")[0].Params
	if string(p) != `{"all":true}` {
		t.Errorf("params = %s, want only all (no empty labels filter)", p)
	}
}

func TestGetTerminalAcceptsPrefixedIDsAndReportsNotFound(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(t7JSON)).Contains(`"terminal":"t7"`)
	fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal")).Contains(`"terminal":"t9"`)

	term, err := h.GetTerminal(context.Background(), "hc:t7")
	if err != nil || term.Address != "t7" {
		t.Fatalf("GetTerminal(hc:t7) = %+v, %v", term, err)
	}
	_, err = h.GetTerminal(context.Background(), "t9")
	if !IsNotFound(err) {
		t.Fatalf("err = %v, want not_found", err)
	}
}

// Setting a label to "" removes it: hc's own "key=" rule.
func TestSetAndRemoveLabels(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.label", herdrtest.Result(t7JSON))

	if _, err := h.SetLabels(context.Background(), "hc:t7", map[string]string{"bermuda.name": "ada"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.RemoveLabels(context.Background(), "t7", "bermuda.name", "bermuda.space"); err != nil {
		t.Fatal(err)
	}
	calls := fake.RPC("terminal.label")
	if len(calls) != 2 {
		t.Fatalf("terminal.label sent %d times", len(calls))
	}
	var term string
	var set, removed map[string]string
	calls[0].Param("terminal", &term)
	calls[0].Param("labels", &set)
	calls[1].Param("labels", &removed)
	if term != "t7" || set["bermuda.name"] != "ada" {
		t.Errorf("set: terminal %q labels %v, want the hc: prefix stripped", term, set)
	}
	if v, ok := removed["bermuda.name"]; !ok || v != "" || removed["bermuda.space"] != "" || len(removed) != 2 {
		t.Errorf("remove sent %v, want both keys with empty values", removed)
	}
}

func TestSetLabelsOnAMissingTerminal(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.label", herdrtest.RPCError("not_found", "no terminal"))
	if _, err := h.SetLabels(context.Background(), "t99", map[string]string{"a": "b"}); !IsNotFound(err) {
		t.Fatalf("err = %v", err)
	}
}

// ---- S2.2: the space of a terminal ----

func termJSON(addr, parent string, labels string) string {
	p := "null"
	if parent != "" {
		p = `"` + parent + `"`
	}
	return `{"address":"` + addr + `","state":"live","parent":` + p + `,"labels":{` + labels + `}}`
}

// (a) the label bermuda.space wins, even when the document disagrees.
func TestSpaceOfTerminalLabelWins(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t2", "", `"bermuda.space":"hc:vs-nightly"`)))
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))

	ref, ok, err := h.SpaceOfTerminal(context.Background(), "hc:t2")
	if err != nil || !ok {
		t.Fatalf("ok = %v, err = %v", ok, err)
	}
	if ref.ID != "hc:vs-nightly" || ref.Source != "label" || ref.Name != "" {
		t.Errorf("ref = %+v", ref)
	}
	if len(fake.RPC("doc.get")) != 0 {
		t.Error("the layout document was read although the label answered")
	}
}

func TestSpaceOfTerminalLabelWithoutPrefixGetsOne(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t2", "", `"bermuda.space":"spa77"`)))
	ref, ok, _ := h.SpaceOfTerminal(context.Background(), "t2")
	if !ok || ref.ID != "hc:spa77" {
		t.Fatalf("ref = %+v", ref)
	}
}

// (b) no label: the space whose tab tree holds the terminal, in the document.
func TestSpaceOfTerminalFromTheLayoutDocument(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t2", "", "")))
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	ref, ok, err := h.SpaceOfTerminal(context.Background(), "t2")
	if err != nil || !ok {
		t.Fatalf("ok = %v, err = %v", ok, err)
	}
	if ref.ID != "hc:spa1" || ref.Name != "bermuda" || ref.Source != "doc" {
		t.Errorf("ref = %+v, want the space with its display name", ref)
	}
}

// (c) neither on the terminal itself: its parent is asked.
func TestSpaceOfTerminalFollowsTheParentChain(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t50", "t3", ""))).Contains(`"terminal":"t50"`)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t3", "", ""))).Contains(`"terminal":"t3"`)
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))

	ref, ok, err := h.SpaceOfTerminal(context.Background(), "t50")
	if err != nil || !ok || ref.ID != "hc:spa2" || ref.Source != "parent doc" {
		t.Fatalf("ref = %+v, ok = %v, err = %v", ref, ok, err)
	}
	// And a parent carrying the label.
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t3", "", `"bermuda.space":"hc:vs-x"`))).Contains(`"terminal":"t3"`)
	ref, ok, _ = h.SpaceOfTerminal(context.Background(), "t50")
	if !ok || ref.ID != "hc:vs-x" || ref.Source != "parent label" {
		t.Fatalf("ref = %+v", ref)
	}
}

// The chain is cut at 8 parents: a terminal 8 hops below a placed one finds it,
// one 9 hops below does not.
func TestSpaceOfTerminalStopsAtEightHops(t *testing.T) {
	for _, tc := range []struct {
		hops  int
		found bool
	}{{8, true}, {9, false}} {
		h, fake := fastHC(t)
		fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
		// The start terminal is tc.hops parents below t1, which is placed in spa1.
		prev := "t1"
		for i := tc.hops - 1; i >= 0; i-- {
			addr := "t" + string(rune('a'+i))
			fake.OnRPC("terminal.get", herdrtest.Result(termJSON(addr, prev, ""))).Contains(`"terminal":"` + addr + `"`)
			prev = addr
		}
		fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t1", "", ""))).Contains(`"terminal":"t1"`)
		// The last one built is the deepest: ta, tc.hops parents below t1.
		_, ok, err := h.SpaceOfTerminal(context.Background(), "ta")
		if err != nil || ok != tc.found {
			t.Errorf("%d hops: ok = %v, err = %v, want ok = %v", tc.hops, ok, err, tc.found)
		}
	}
}

func TestSpaceOfTerminalInNoSpace(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t9", "", "")))
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	_, ok, err := h.SpaceOfTerminal(context.Background(), "t9")
	if err != nil || ok {
		t.Fatalf("ok = %v, err = %v, want no space and no error", ok, err)
	}
}

func TestSpaceOfTerminalThatIsGoneIsInNoSpace(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal"))
	_, ok, err := h.SpaceOfTerminal(context.Background(), "t404")
	if err != nil || ok {
		t.Fatalf("ok = %v, err = %v", ok, err)
	}
}

// A real failure is not "no space": the caller must be able to tell them apart.
func TestSpaceOfTerminalReportsRealFailures(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.RPCError("unavailable", "core down"))
	if _, _, err := h.SpaceOfTerminal(context.Background(), "t1"); !IsKind(err, "unavailable") {
		t.Fatalf("err = %v", err)
	}
	h2, fake2 := fastHC(t)
	fake2.OnRPC("terminal.get", herdrtest.Result(termJSON("t1", "", "")))
	fake2.OnRPC("doc.get", herdrtest.RPCError("unavailable", "core down"))
	if _, _, err := h2.SpaceOfTerminal(context.Background(), "t1"); !IsKind(err, "unavailable") {
		t.Fatalf("err = %v", err)
	}
}

// A finder that already knows the terminals asks hc nothing about them, and
// reads the layout document once however many it resolves.
func TestSpaceFinderUsesKnownTerminalsAndReadsTheDocumentOnce(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(appDocJSON))
	known := []Terminal{
		{Address: "t1", State: "live"}, {Address: "t3", State: "live"},
		{Address: "t60", State: "live", Parent: "t3"},
	}
	f := h.NewSpaceFinder(known)
	for addr, want := range map[string]string{"hc:t1": "hc:spa1", "t3": "hc:spa2", "t60": "hc:spa2"} {
		ref, ok, err := f.Find(context.Background(), addr)
		if err != nil || !ok || ref.ID != want {
			t.Errorf("Find(%s) = %+v, %v, %v, want %s", addr, ref, ok, err, want)
		}
	}
	if n := len(fake.RPC("terminal.get")); n != 0 {
		t.Errorf("terminal.get sent %d times for terminals already listed", n)
	}
	if n := len(fake.RPC("doc.get")); n != 1 {
		t.Errorf("layout document read %d times, want 1", n)
	}
}

// ---- S3.10 / S4.1a: owned kill + rm ----

func TestKillOwnedKillsThenRemovesARunTerminal(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t7", "", `"bermuda.run":"r1"`)))
	fake.OnCLI("kill", herdrtest.Out(`{"address":"t7","state":"finished"}`))
	fake.OnCLI("rm", herdrtest.Out(`{"removed":"t7"}`))

	if err := h.KillOwned(context.Background(), "hc:t7"); err != nil {
		t.Fatalf("KillOwned: %v", err)
	}
	cli := fake.CLI("")
	if len(cli) != 2 || cli[0].Line() != "kill t7" || cli[1].Line() != "rm t7" {
		t.Fatalf("hc was run as %v, want kill t7 then rm t7", cli)
	}
}

func TestKillOwnedAcceptsTheOwnedFlag(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t8", "", `"bermuda.owned":"1","bermuda.space":"hc:vs-x"`)))
	fake.OnCLI("kill", herdrtest.Out("{}"))
	fake.OnCLI("rm", herdrtest.Out("{}"))
	if err := h.KillOwned(context.Background(), "t8"); err != nil {
		t.Fatal(err)
	}
	if len(fake.CLI("kill t8")) != 1 {
		t.Error("an owned=1 terminal was not killed")
	}
}

// Never kill a terminal bermuda did not start: not a person's shell, not a
// terminal that merely carries other bermuda labels, not owned=0.
func TestKillOwnedRefusesTerminalsBermudaDidNotStart(t *testing.T) {
	for name, labels := range map[string]string{
		"no labels":            "",
		"other bermuda labels": `"bermuda.name":"ada","bermuda.space":"hc:vs-x","bermuda.board":"1"`,
		"owned is not 1":       `"bermuda.owned":"0"`,
		"empty run label":      `"bermuda.run":""`,
		"someone else's":       `"herdr.space":"spa1"`,
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t1", "", labels)))
			err := h.KillOwned(context.Background(), "t1")
			if !errors.Is(err, ErrNotOwned) {
				t.Fatalf("err = %v, want ErrNotOwned", err)
			}
			if !strings.Contains(err.Error(), "hc:t1") {
				t.Errorf("error %q does not name the terminal", err)
			}
			if got := fake.CLI(""); len(got) != 0 {
				t.Errorf("hc was run as %v against a terminal that is not bermuda's", got)
			}
		})
	}
}

func TestKillOwnedIsIdempotent(t *testing.T) {
	t.Run("already gone", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal"))
		if err := h.KillOwned(context.Background(), "t7"); err != nil {
			t.Fatalf("err = %v", err)
		}
		if len(fake.CLI("")) != 0 {
			t.Error("hc was run for a terminal that does not exist")
		}
	})
	t.Run("already finished", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("terminal.get", herdrtest.Result(`{"address":"t7","state":"finished","labels":{"bermuda.run":"r1"}}`))
		fake.OnCLI("rm", herdrtest.Out("{}"))
		if err := h.KillOwned(context.Background(), "t7"); err != nil {
			t.Fatal(err)
		}
		if len(fake.CLI("kill")) != 0 {
			t.Error("a finished terminal was killed")
		}
		if len(fake.CLI("rm t7")) != 1 {
			t.Error("a finished terminal was not removed")
		}
	})
	t.Run("vanishes between get and kill", func(t *testing.T) {
		h, fake := fastHC(t)
		fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t7", "", `"bermuda.run":"r1"`)))
		fake.OnCLI("kill", herdrtest.CLIError("not_found", "gone"))
		fake.OnCLI("rm", herdrtest.CLIError("not_found", "gone"))
		if err := h.KillOwned(context.Background(), "t7"); err != nil {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestKillOwnedWaitsForAKilledTerminalToBeRemovable(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t7", "", `"bermuda.run":"r1"`)))
	fake.OnCLI("kill", herdrtest.Out("{}"))
	fake.OnCLI("rm", herdrtest.CLIError("live", "still running"), herdrtest.CLIError("live", "still running"), herdrtest.Out("{}"))
	if err := h.KillOwned(context.Background(), "t7"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if n := len(fake.CLI("rm")); n != 3 {
		t.Errorf("rm tried %d times, want 3", n)
	}
}

// A terminal that ends between the get and the kill is a terminal killed: the
// remove still runs, or it would stay listed.
func TestKillOwnedRemovesATerminalThatFinishedBeforeTheKill(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t7", "", `"bermuda.run":"r1"`)))
	fake.OnCLI("kill", herdrtest.CLIError("finished", "already ended"))
	fake.OnCLI("rm", herdrtest.Out("{}"))
	if err := h.KillOwned(context.Background(), "t7"); err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(fake.CLI("rm t7")) != 1 {
		t.Error("the terminal that finished first was not removed")
	}
}

func TestKillOwnedReportsAKillThatFailed(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t7", "", `"bermuda.run":"r1"`)))
	fake.OnCLI("kill", herdrtest.CLIError("unavailable", "busy"))
	err := h.KillOwned(context.Background(), "t7")
	if !IsKind(err, "unavailable") {
		t.Fatalf("err = %v", err)
	}
	if len(fake.CLI("rm")) != 0 {
		t.Error("rm ran after a failed kill")
	}
}

func TestKillOwnedGivesUpWhenRemoveStaysLive(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(termJSON("t7", "", `"bermuda.run":"r1"`)))
	fake.OnCLI("kill", herdrtest.Out("{}"))
	fake.OnCLI("rm", herdrtest.CLIError("live", "still running"))
	err := h.KillOwned(context.Background(), "t7")
	if !IsKind(err, "live") || len(fake.CLI("rm")) != ownedRemoveAttempts {
		t.Fatalf("err = %v after %d rm attempts, want %d", err, len(fake.CLI("rm")), ownedRemoveAttempts)
	}
}
