package mention

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// Thread delivery on herdr-core. Every test talks to a stand-in hc from the
// herdrtest kit: the real core is never reached, and nothing is typed into a real
// terminal.

const hcAppDoc = `{"value":{"spaces":[
 {"id":"spa1","name":"","folder":"/Users/x/Projects/bermuda","tabs":[
   {"id":"tb1","name":"","root":{"id":"r1","type":"row","children":[
      {"id":"b1","type":"block","content":{"terminal":"t1"}},
      {"id":"b2","type":"block","content":{"terminal":"t2"}}]}}]},
 {"id":"spa2","name":"Docs","folder":"/Users/x/docs","tabs":[
   {"id":"tb2","name":"edit","root":{"id":"r2","type":"row","children":[{"id":"b3","type":"block","content":{"terminal":"t3"}},{"id":"b4","type":"block","content":{"terminal":"t4"}}]}}]}
 ]},"version":12}`

type hcTerm struct {
	addr, name, cwd string
	labels          map[string]string
	status          string // "" means no agent status
}

func (x hcTerm) json() string {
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
	if x.status != "" {
		m["status"] = map[string]string{"app": "claude-code", "state": x.status}
	} else {
		m["status"] = nil
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func hcTerminals(terms ...hcTerm) herdrtest.Reply {
	parts := make([]string, len(terms))
	for i, x := range terms {
		parts[i] = x.json()
	}
	return herdrtest.Result(`{"hidden_finished":0,"machines":[],"terminals":[` + strings.Join(parts, ",") + `]}`)
}

// hcHerd is a Herd over a stand-in hc whose timings are test-sized.
func hcHerd(t *testing.T, terms ...hcTerm) (Herd, *herdrtest.Fake) {
	t.Helper()
	fake := herdrtest.NewHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(hcAppDoc))
	fake.OnRPC("terminal.list", hcTerminals(terms...))
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	return FromHerdr(&herdr.HC{
		Bin: fake.Bin(), AppBin: "/nonexistent/herdr-app", CallTimeout: 2 * time.Second,
		SendRetryEvery: 10 * time.Millisecond, SendRetryFor: 120 * time.Millisecond, SendTotal: 400 * time.Millisecond,
	}), fake
}

func targets(r Result) string {
	var out []string
	for _, d := range r.Delivered {
		out = append(out, d.Agent.Target)
	}
	return strings.Join(out, ",")
}

// ---- S2.1: self ----

func TestMeIsTheHCTerminalUnderHerdrCore(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"hc terminal only", map[string]string{"HC_TERMINAL_ID": "t7"}, "hc:t7"},
		{"pane only", map[string]string{"HERDR_PANE_ID": "w1:p7"}, "w1:p7"},
		{"neither", nil, ""},
		{"both, nothing pinned: S1.2 prefers hc", map[string]string{"HC_TERMINAL_ID": "t7", "HERDR_PANE_ID": "w1:p7"}, "hc:t7"},
		{"both, HERDR_BIN_PATH pins the TUI", map[string]string{"HC_TERMINAL_ID": "t7", "HERDR_PANE_ID": "w1:p7", "HERDR_BIN_PATH": "/x/herdr"}, "w1:p7"},
		{"both, BERMUDA_HERDR=tui", map[string]string{"HC_TERMINAL_ID": "t7", "HERDR_PANE_ID": "w1:p7", "BERMUDA_HERDR": "tui"}, "w1:p7"},
		{"both, BERMUDA_HERDR=hc beats HERDR_BIN_PATH", map[string]string{"HC_TERMINAL_ID": "t7", "HERDR_PANE_ID": "w1:p7", "BERMUDA_HERDR": "hc", "HERDR_BIN_PATH": "/x/herdr"}, "hc:t7"},
		{"an id already prefixed is not prefixed twice", map[string]string{"HC_TERMINAL_ID": "hc:t7"}, "hc:t7"},
		{"blank counts as unset", map[string]string{"HC_TERMINAL_ID": "  ", "HERDR_PANE_ID": "w1:p7"}, "w1:p7"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, k := range []string{"HC_TERMINAL_ID", "HERDR_PANE_ID", "HERDR_BIN_PATH", "BERMUDA_HERDR"} {
				t.Setenv(k, "")
			}
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			if got := Me("ada"); got.Target != tc.want || got.Name != "ada" {
				t.Errorf("Me = %+v, want target %q, name ada", got, tc.want)
			}
		})
	}
}

// The speaker's id is what @all skips, and it has to be spelled the way Live
// spells every hc agent.
func TestAtAllSkipsTheSpeakerOnHC(t *testing.T) {
	t.Setenv("HERDR_PANE_ID", "")
	t.Setenv("HERDR_BIN_PATH", "")
	t.Setenv("BERMUDA_HERDR", "")
	t.Setenv("HC_TERMINAL_ID", "t1")
	h, fake := hcHerd(t,
		hcTerm{addr: "t1", status: "working"}, hcTerm{addr: "t2", status: "idle"}, hcTerm{addr: "t3", status: "idle"})
	msg := Message{Thread: "bermuda", Author: "ada", Body: "@all stand up", Workspace: "hc:spa1"}
	r, err := Deliver(context.Background(), h, msg, Me("ada"))
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(r); got != "hc:t2" {
		t.Errorf("told %q, want only hc:t2: the speaker t1 is skipped and t3 is in another space", got)
	}
	if sent := fake.CLI("send"); len(sent) != 1 || sent[0].Args[1] != "t2" {
		t.Errorf("hc send ran as %v", sent)
	}
}

// ---- S2.5/S2.6: who is live, and who a name reaches ----

func TestHCLiveCarriesTheFieldsAMentionResolvesOn(t *testing.T) {
	h, _ := hcHerd(t,
		hcTerm{addr: "t1", name: "main", cwd: "/w/bermuda", status: "working", labels: map[string]string{"bermuda.name": "ada"}},
		hcTerm{addr: "t3", name: "docs-pane", cwd: "/w/docs", status: "idle"},
		hcTerm{addr: "t5", cwd: "/w/solo", labels: map[string]string{"bermuda.board": "1", "bermuda.name": "board"}}, // the board
		hcTerm{addr: "t6", cwd: "/w/plain"}, // a shell: no status, no name
	)
	live, err := h.Live(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 2 {
		t.Fatalf("live = %+v, want the two agents", live)
	}
	a, b := live[0], live[1]
	if a.Target != "hc:t1" || a.Name != "ada" || a.Label != "main" || a.Dir != "/w/bermuda" || a.Workspace != "hc:spa1" {
		t.Errorf("first agent = %+v", a)
	}
	// Not registered: no Name, so its terminal name is a looser one (the label).
	if b.Target != "hc:t3" || b.Name != "" || b.Label != "docs-pane" || b.Dir != "/w/docs" || b.Workspace != "hc:spa2" {
		t.Errorf("second agent = %+v", b)
	}
}

// S2.6: a registered name (bermuda.name) is deliberate and outranks every looser
// match, and a terminal's own hc name is only a looser one.
func TestHCRegisteredNameOutranksTerminalNamesAndDirectories(t *testing.T) {
	h, _ := hcHerd(t,
		hcTerm{addr: "t1", cwd: "/w/x", status: "idle", labels: map[string]string{"bermuda.name": "ada"}}, // registered
		hcTerm{addr: "t2", name: "ada", cwd: "/w/y", status: "idle"},                                      // just named ada by hc
		hcTerm{addr: "t3", cwd: "/w/ada", status: "idle"},                                                 // in a directory called ada
	)
	r, err := Deliver(context.Background(), h, Message{Thread: "g", Author: "bo", Body: "@ada ping"}, Self{})
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(r); got != "hc:t1" {
		t.Errorf("@ada told %q, want only the agent registered as ada", got)
	}
}

// With nobody registered, the terminal name and the directory both answer, and
// every match is told: loose matching is the default when nothing is deliberate.
func TestHCWithNoRegisteredNameTerminalNameAndDirectoryBothAnswer(t *testing.T) {
	h, _ := hcHerd(t,
		hcTerm{addr: "t2", name: "ada", cwd: "/w/y", status: "idle"},
		hcTerm{addr: "t3", cwd: "/w/ada", status: "idle"},
		hcTerm{addr: "t4", cwd: "/w/other", status: "idle"},
	)
	r, err := Deliver(context.Background(), h, Message{Thread: "g", Author: "bo", Body: "@ada ping"}, Self{})
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(r); got != "hc:t2,hc:t3" {
		t.Errorf("@ada told %q, want the named terminal and the one in the ada directory", got)
	}
}

func TestHCMentionsAreCaseInsensitiveAndDeliverOncePerAgent(t *testing.T) {
	h, fake := hcHerd(t, hcTerm{addr: "t1", cwd: "/w/x", status: "idle", labels: map[string]string{"bermuda.name": "Ada"}})
	r, err := Deliver(context.Background(), h, Message{Thread: "g", Author: "bo", Body: "@ADA and @ada and @x"}, Self{})
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(r); got != "hc:t1" {
		t.Errorf("told %q, want t1 once", got)
	}
	if n := len(fake.CLI("send")); n != 1 {
		t.Errorf("hc send ran %d times, want 1", n)
	}
}

// ---- S2.7: what is typed ----

func TestHCDeliversTheThreadPrefixedLineToTheTerminal(t *testing.T) {
	h, fake := hcHerd(t, hcTerm{addr: "t7", status: "idle", labels: map[string]string{"bermuda.name": "bo"}})
	r, err := Deliver(context.Background(), h, Message{Thread: "bermuda", Author: "ada", Body: "@bo are you there?"}, Self{})
	if err != nil || len(r.Delivered) != 1 {
		t.Fatalf("Deliver = %+v, %v", r, err)
	}
	sent := fake.CLI("send")
	want := "[thread bermuda] ada: @bo are you there?"
	if len(sent) != 1 || sent[0].Args[1] != "t7" || sent[0].Args[len(sent[0].Args)-1] != want {
		t.Fatalf("hc send ran as %v, want send t7 -- %q", sent, want)
	}
}

// One target that never settles is reported "not delivered: <message>"; the post
// is not affected and the other targets are told.
func TestHCAFailingTargetIsReportedAndTheOthersStillGetTheirs(t *testing.T) {
	h, fake := hcHerd(t,
		hcTerm{addr: "t1", cwd: "/w/a", status: "idle", labels: map[string]string{"bermuda.name": "a"}},
		hcTerm{addr: "t2", cwd: "/w/b", status: "idle", labels: map[string]string{"bermuda.name": "b"}},
		hcTerm{addr: "t3", cwd: "/w/c", status: "idle", labels: map[string]string{"bermuda.name": "c"}},
	)
	fake.OnCLI("send t2", herdrtest.CLIError("unavailable", "t2 is still starting: its output has not settled"))

	r, err := Deliver(context.Background(), h, Message{Thread: "g", Author: "z", Body: "@a @b @c go"}, Self{})
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(r); got != "hc:t1,hc:t3" {
		t.Errorf("delivered to %q, want t1 and t3", got)
	}
	if len(r.Failed) != 1 || r.Failed[0].Agent.Target != "hc:t2" {
		t.Fatalf("failed = %+v, want t2", r.Failed)
	}
	var out strings.Builder
	Report(&out, r)
	if !strings.Contains(out.String(), "not delivered: t2 is still starting: its output has not settled") ||
		!strings.Contains(out.String(), "the message is still in the thread") {
		t.Errorf("report = %q", out.String())
	}
}

// Delivery gets the S2.7 window, not the TUI's 5 s per-call bound: a bound that
// short would cut the retry and report a timeout for what is a terminal that has
// not settled yet.
func TestHCDeliveryIsNotCutOffByTheTUIsCallTimeout(t *testing.T) {
	if got := thrDeliverTimeout(&herdr.HC{}, callTimeout); got < herdr.DefaultSendTotal {
		t.Errorf("hc delivery bound = %v, want at least the %v total per target", got, herdr.DefaultSendTotal)
	}
	if got := thrDeliverTimeout(&herdrcli.Client{}, callTimeout); got != callTimeout {
		t.Errorf("TUI delivery bound = %v, want it unchanged at %v", got, callTimeout)
	}

	// And in use: eight refusals at 10 ms outlast a 50 ms per-call bound, which
	// would have turned delivery into a timeout.
	fake := herdrtest.NewHC(t)
	fake.OnCLI("send", herdrtest.Replies(
		herdrtest.Repeat(herdrtest.CLIError("unavailable", "still starting"), 8),
		herdrtest.Out(`{"started":true}`))...)
	c := &herdr.HC{Bin: fake.Bin(), CallTimeout: 5 * time.Second,
		SendRetryEvery: 20 * time.Millisecond, SendRetryFor: 15 * time.Second, SendTotal: 18 * time.Second}
	err := herd{client: c, timeout: 50 * time.Millisecond}.Deliver(context.Background(), "hc:t7", "hi")
	if err != nil {
		t.Fatalf("Deliver = %v, want it to outlast the per-call bound while the terminal settles", err)
	}
	if n := len(fake.CLI("send")); n != 9 {
		t.Errorf("hc send ran %d times, want 8 refusals and the delivery", n)
	}
}

// The TUI's bound is untouched: a wedged herdr still costs a post five seconds.
func TestTUIDeliveryKeepsItsBound(t *testing.T) {
	bin := stubHerdr(t, agentsJSON(""), panesJSON(""))
	h := herd{client: bin, timeout: 5 * time.Second}
	if got := thrDeliverTimeout(h.client, h.timeout); got != 5*time.Second {
		t.Errorf("bound = %v", got)
	}
}

// ---- S2.8: @all ----

func TestHCAtAllReachesTheThreadsSpaceOnly(t *testing.T) {
	h, _ := hcHerd(t,
		hcTerm{addr: "t1", status: "idle"}, hcTerm{addr: "t2", status: "idle"},
		hcTerm{addr: "t3", status: "idle"}, hcTerm{addr: "t4", status: "working"},
		hcTerm{addr: "t9", status: "idle"}, // in no space
	)
	r, err := Deliver(context.Background(), h, Message{Thread: "docs", Author: "z", Body: "@all hello", Workspace: "hc:spa2"}, Self{Target: "hc:t3"})
	if err != nil {
		t.Fatal(err)
	}
	if got := targets(r); got != "hc:t4" {
		t.Errorf("@all told %q, want hc:t4: Docs is spa2, the speaker t3 is skipped, spa1 and the unplaced t9 are other places", got)
	}
}

func TestHCAtAllInAThreadWithNoSpaceIsRefusedAndTheOthersStandAlone(t *testing.T) {
	h, fake := hcHerd(t, hcTerm{addr: "t1", status: "idle", labels: map[string]string{"bermuda.name": "bo"}})
	r, err := Deliver(context.Background(), h, Message{Thread: "global", Author: "z", Body: "@all @bo hello"}, Self{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Refused) != 1 || r.Refused[0] != "all" {
		t.Errorf("refused = %v, want @all", r.Refused)
	}
	if got := targets(r); got != "hc:t1" {
		t.Errorf("@bo told %q, want t1: naming an agent is not bounded by a space", got)
	}
	if n := len(fake.CLI("send")); n != 1 {
		t.Errorf("hc send ran %d times, want 1", n)
	}
}

// ---- S2.9: nobody, and hc down ----

func TestHCNobodyLiveAnswersToAName(t *testing.T) {
	h, fake := hcHerd(t, hcTerm{addr: "t1", status: "idle", labels: map[string]string{"bermuda.name": "bo"}})
	r, err := Deliver(context.Background(), h, Message{Thread: "g", Author: "z", Body: "@ghost hello"}, Self{})
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	Report(&out, r)
	if !strings.Contains(out.String(), "nobody live answers to @ghost") {
		t.Errorf("report = %q", out.String())
	}
	if len(fake.CLI("send")) != 0 {
		t.Error("something was typed although nobody answers to ghost")
	}
}

// hc itself failing is the error Deliver returns (the caller prints "could not
// ask herdr who is live"), never an empty list read as "nobody".
func TestHCFailingToListIsAnErrorNotNobody(t *testing.T) {
	fake := herdrtest.NewHC(t)
	fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "core is restarting"))
	h := FromHerdr(&herdr.HC{Bin: fake.Bin(), CallTimeout: time.Second})
	_, err := Deliver(context.Background(), h, Message{Thread: "g", Author: "z", Body: "@bo hello"}, Self{})
	if err == nil || !strings.Contains(err.Error(), "core is restarting") {
		t.Fatalf("err = %v", err)
	}
	h = FromHerdr(&herdr.HC{Bin: "/nonexistent/hc", CallTimeout: time.Second})
	if _, err := Deliver(context.Background(), h, Message{Thread: "g", Author: "z", Body: "@bo hello"}, Self{}); err == nil {
		t.Fatal("no hc at all is not nobody")
	}
}

// A message that names nobody never asks hc anything.
func TestHCNoMentionsAsksNothing(t *testing.T) {
	h, fake := hcHerd(t)
	if _, err := Deliver(context.Background(), h, Message{Thread: "g", Author: "z", Body: "gog configured"}, Self{}); err != nil {
		t.Fatal(err)
	}
	if len(fake.Calls()) != 0 {
		t.Errorf("hc was asked %v", fake.Calls())
	}
}
