package mention

import (
	"context"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

// R4 (S2.6): a mention resolves in two tiers. Tier 1 is the registered name,
// the bermuda.name label and nothing else; the terminal's own hc name never
// answers it. Tier 2 is one union of everything looser: the hc terminal name and
// the working directory's basename.

// The live list is built from ThrLive, which keeps the registered name apart
// from the terminal's own. A backend that is not an hc one (and so has no
// ThrLive) would have to go through AgentList, whose name falls back to the
// terminal name, which would put a terminal name in tier 1.
var _ thrLister = (*herdr.HC)(nil)

// An hc terminal named ada, registered as somebody else, does not win tier 1 for
// @ada: nobody is registered as ada, so tier 2 answers, and it is a union, so the
// agent that merely sits in a directory called ada is told too.
func TestFXTerminalNamedXButRegisteredAsOtherDoesNotWinTier1(t *testing.T) {
	h, _ := hcHerd(t,
		hcTerm{addr: "t1", name: "ada", cwd: "/w/x", status: "idle", labels: map[string]string{"bermuda.name": "bo"}},
		hcTerm{addr: "t2", cwd: "/w/ada", status: "idle"},
		hcTerm{addr: "t3", cwd: "/w/other", status: "idle"},
	)
	r, err := Deliver(context.Background(), h, Message{Thread: "g", Author: "z", Body: "@ada ping"}, Self{})
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(r); got != "hc:t1,hc:t2" {
		t.Errorf("@ada told %q, want hc:t1,hc:t2: the terminal named ada and the one in the ada directory share tier 2; "+
			"a terminal name that won tier 1 would have left t2 out", got)
	}
}

// The same terminal is reached by its registered name, and only by that name's
// tier: @bo is tier 1 and reaches it alone.
func TestFXRegisteredNameIsTier1EvenWhenAnotherTerminalIsNamedTheSame(t *testing.T) {
	h, _ := hcHerd(t,
		hcTerm{addr: "t1", name: "ada", cwd: "/w/x", status: "idle", labels: map[string]string{"bermuda.name": "bo"}},
		hcTerm{addr: "t2", name: "bo", cwd: "/w/y", status: "idle"}, // only named bo by hc
		hcTerm{addr: "t3", cwd: "/w/bo", status: "idle"},            // only in a directory called bo
	)
	r, err := Deliver(context.Background(), h, Message{Thread: "g", Author: "z", Body: "@bo ping"}, Self{})
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(r); got != "hc:t1" {
		t.Errorf("@bo told %q, want only hc:t1, the agent registered as bo", got)
	}
}

// Once somebody is registered as ada, that agent alone answers @ada, whatever
// else is named ada or labelled otherwise, and the case of the registration does
// not matter.
func TestFXRegisteredAdaOutranksATerminalNamedAdaLabelledOtherwise(t *testing.T) {
	h, _ := hcHerd(t,
		hcTerm{addr: "t1", name: "ada", cwd: "/w/ada", status: "idle", labels: map[string]string{"bermuda.agent": "zed", "bermuda.title": "ada"}},
		hcTerm{addr: "t2", name: "bo", cwd: "/w/x", status: "idle", labels: map[string]string{"bermuda.name": "ADA"}},
	)
	r, err := Deliver(context.Background(), h, Message{Thread: "g", Author: "z", Body: "@ada ping"}, Self{})
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(r); got != "hc:t2" {
		t.Errorf("@ada told %q, want only hc:t2: registered as ADA, matched case-insensitively", got)
	}
}

// Tier 1 is the whole registered name: a registration that merely contains or
// starts with the mentioned text is not a match, so tier 2 still answers.
func TestFXRegisteredNameIsMatchedWholeNotAsAPrefix(t *testing.T) {
	h, _ := hcHerd(t,
		hcTerm{addr: "t1", cwd: "/w/x", status: "idle", labels: map[string]string{"bermuda.name": "ada-2"}},
		hcTerm{addr: "t2", name: "ada", cwd: "/w/y", status: "idle"},
	)
	r, err := Deliver(context.Background(), h, Message{Thread: "g", Author: "z", Body: "@ada ping"}, Self{})
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(r); got != "hc:t2" {
		t.Errorf("@ada told %q, want only hc:t2 (ada-2 is a different registered name)", got)
	}
}

// A terminal that is only named (no bermuda.name) carries that name as its
// label for tier 2, and as no registered name at all.
func TestFXLiveKeepsTheTerminalNameOutOfTheRegisteredName(t *testing.T) {
	h, _ := hcHerd(t,
		hcTerm{addr: "t1", name: "ada", cwd: "/w/x", status: "idle"},
		hcTerm{addr: "t2", name: "ada2", cwd: "/w/y", status: "idle", labels: map[string]string{"bermuda.name": "bo"}},
	)
	live, err := h.Live(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 2 {
		t.Fatalf("live = %+v", live)
	}
	if a := live[0]; a.Name != "" || a.Label != "ada" || a.AnsweredByName("ada") || !a.Answers("ada") {
		t.Errorf("a terminal that is only named ada: %+v; want no registered name, the name as a looser one", a)
	}
	if b := live[1]; b.Name != "bo" || b.Label != "ada2" || b.AnsweredByName("ada2") || !b.AnsweredByName("bo") {
		t.Errorf("a terminal named ada2 registered as bo: %+v", b)
	}
}

// The tiers on Agent values directly, for every pair of names: only Name answers
// tier 1; Label, directory basename and Name together answer tier 2.
func TestFXTierOneIsTheRegisteredNameOnly(t *testing.T) {
	a := Agent{Target: "hc:t1", Name: "bo", Label: "ada", Dir: "/w/cy"}
	for name, tier1 := range map[string]bool{"bo": true, "BO": true, "ada": false, "cy": false, "": false} {
		if got := a.AnsweredByName(name); got != tier1 {
			t.Errorf("AnsweredByName(%q) = %v, want %v", name, got, tier1)
		}
	}
	for name, tier2 := range map[string]bool{"bo": true, "ada": true, "ADA": true, "cy": true, "nobody": false, "": false} {
		if got := a.Answers(name); got != tier2 {
			t.Errorf("Answers(%q) = %v, want %v", name, got, tier2)
		}
	}
	// pickTargets over agents, one in each place.
	live := []Agent{
		{Target: "hc:t1", Label: "ada"},
		{Target: "hc:t2", Dir: "/w/ada"},
		{Target: "hc:t3", Name: "ada"},
	}
	if got := pickTargets("ada", live); len(got) != 1 || got[0].Target != "hc:t3" {
		t.Errorf("pickTargets with a registered ada = %+v, want only hc:t3", got)
	}
	if got := pickTargets("ada", live[:2]); len(got) != 2 {
		t.Errorf("pickTargets with nobody registered = %+v, want the label and the directory together", got)
	}
}

// Production builds its herd from herdr.Shared(), not from an HC made by hand.
// Under BERMUDA_HERDR=hc that is a bare *HC, so Live reads the registered name
// apart from the terminal name (a wrapper, or any backend without ThrLive, would
// fall back to AgentList, whose name falls back to the terminal name: tier 1
// would then match on it).
func TestFXTheSharedHCBackendKeepsTheRegisteredNameApart(t *testing.T) {
	for _, k := range []string{"HERDR_BIN_PATH", "HC_TERMINAL_ID", "HERDR_PANE_ID", "HERDR_SOCKET_PATH"} {
		t.Setenv(k, "")
	}
	t.Setenv(herdr.EnvBackend, "hc")
	fake := herdrtest.NewHC(t).Use(herdr.EnvHCBin)
	fake.OnRPC("doc.get", herdrtest.Result(hcAppDoc))
	fake.OnRPC("terminal.list", hcTerminals(
		hcTerm{addr: "t1", name: "ada", cwd: "/w/x", status: "idle", labels: map[string]string{"bermuda.name": "bo"}},
		hcTerm{addr: "t2", name: "ada2", cwd: "/w/y", status: "idle", labels: map[string]string{"bermuda.name": "ada"}},
	))
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	herdr.ResetShared()
	t.Cleanup(herdr.ResetShared)

	backend := herdr.Shared()
	if _, ok := backend.(thrLister); !ok {
		t.Fatalf("herdr.Shared() under hc is a %T, which has no ThrLive: tier 1 would match terminal names", backend)
	}
	r, err := Deliver(context.Background(), FromHerdr(backend), Message{Thread: "g", Author: "z", Body: "@ada ping"}, Self{})
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(r); got != "hc:t2" {
		t.Errorf("@ada told %q, want only hc:t2: registered as ada, while t1 is merely named ada", got)
	}
}

// Tier 2 is the terminal's hc name and the directory's basename. The other
// labels bermuda puts on a terminal describe its run, not who it is: a value such
// as bermuda.state=idle must not make "@idle" reach every idle agent. (R4's "other
// labels" is the TUI's pane label, whose hc analogue is the terminal name:
// bm-orch confirmed, no other label values.)
func TestFXRunLabelsAreNotNamesAnAgentAnswersTo(t *testing.T) {
	h, fake := hcHerd(t,
		hcTerm{addr: "t1", cwd: "/w/x", status: "idle", labels: map[string]string{
			"bermuda.state": "idle", "bermuda.title": "nightly", "bermuda.job": "nightly-job"}},
	)
	r, err := Deliver(context.Background(), h, Message{Thread: "g", Author: "z", Body: "@idle @nightly @nightly-job hi"}, Self{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Delivered) != 0 || len(r.Missed) != 3 {
		t.Errorf("delivered %v, missed %v: label values are not names", targets(r), r.Missed)
	}
	if n := len(fake.CLI("send")); n != 0 {
		t.Errorf("hc send ran %d times", n)
	}
}
