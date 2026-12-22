package herdr

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// ---- R25: the id of a space ----

func TestFDSpaceSlugKeepsWhatTellsTwoRunsApart(t *testing.T) {
	const flow = "nightly-marketplace-listing-health-report"
	for _, tc := range []struct{ label, want string }{
		{"FLOWS:heals:aB3dE6", "flows-heals-ab3de6"},                                                     // short: nothing cut
		{"FLOWS:" + flow + ":aB3dE6", "flows-nightly-marketplace-listing-ab3de6"},                        // the flow id is cut
		{"FLOWS:" + strings.Repeat("x", 60) + ":a_3-E6", "flows-" + strings.Repeat("x", 27) + "-a-3-e6"}, // as slugged
		{"notes: " + strings.Repeat("word ", 12), "notes-word-word-word-word-word-word-word"},            // no short last part to keep
		{strings.Repeat("abcd ", 30), "abcd-abcd-abcd-abcd-abcd-abcd-abcd-abcd"},                         // no colon at all
	} {
		got := spcSlug(tc.label)
		if got != tc.want || len(got) > spcMaxSlug {
			t.Errorf("spcSlug(%q) = %q (%d), want %q", tc.label, got, len(got), tc.want)
		}
	}
}

// ---- R26, R33: closing a space ----

func fdSpace(t *testing.T) (*HC, *herdrtest.Fake) {
	t.Helper()
	h, fake := fastHC(t)
	t.Setenv("HC_TERMINAL_ID", "t1")
	lab := map[string]string{"bermuda.space": "hc:vs-flow", "bermuda.owned": "1"}
	fake.OnRPC("terminal.list", spcTermList(spcTerm("t1", "live", lab), spcTerm("t2", "live", lab)))
	fake.OnRPC("terminal.get", herdrtest.Result(spcTerm("t2", "live", lab)))
	fake.OnCLI("kill", herdrtest.Out("{}"))
	fake.OnCLI("rm", herdrtest.Out("{}"))
	fake.OnRPC("doc.get", herdrtest.Result(spcDocAt(4, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/f")})))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":5}`))
	return h, fake
}

func fdEnded(fake *herdrtest.Fake) string {
	var out []string
	for _, c := range fake.CLI("") {
		out = append(out, c.Line())
	}
	return strings.Join(out, ", ")
}

func TestFDCloseSpaceHandsBackTheCallersOwnTerminal(t *testing.T) {
	h, fake := fdSpace(t)
	own, err := h.FdCloseSpace(context.Background(), "hc:vs-flow", nil)
	if err != nil || own != "hc:t1" {
		t.Fatalf("own %q, err %v", own, err)
	}
	if got := fdEnded(fake); got != "kill t2, rm t2" {
		t.Errorf("ran %q, want everything but t1 ended", got)
	}
	if spaces, _, _ := spcWritten(t, fake); len(spaces) != 0 {
		t.Errorf("spaces = %v: the entry must be gone before the caller ends itself", spaces)
	}

	// The entry has gone already and the terminal has not: it is still handed back.
	h, fake = fdSpace(t)
	fake.OnRPC("doc.get", herdrtest.Result(spcNoDoc))
	if own, err := h.FdCloseSpace(context.Background(), "hc:vs-flow", nil); own != "hc:t1" || !herdrcli.Code(err, CodeWorkspaceGone) {
		t.Errorf("own %q, err %v, want t1 and the gone class", own, err)
	}
	// Another terminal would not go: the close is to be repeated, from t1.
	h, fake = fdSpace(t)
	fake.OnCLI("kill t2", herdrtest.CLIError("unavailable", "busy"))
	if own, err := h.FdCloseSpace(context.Background(), "hc:vs-flow", nil); own != "" || err == nil {
		t.Errorf("own %q, err %v, want no terminal to end and the failure", own, err)
	}
}

func TestFDCloseSpaceAsksWhoseItIsBeforeTouchingAnything(t *testing.T) {
	for name, tc := range map[string]struct {
		doc    herdrtest.Reply
		mine   bool
		asked  string
		closed bool
		gone   bool
	}{
		"mine":              {herdrtest.Result(spcDocAt(4, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/f")})), true, "Flow", true, false},
		"somebody else's":   {herdrtest.Result(spcDocAt(4, map[string]string{"hc:vs-flow": spcEntryJSON("Theirs", "/f")})), false, "Theirs", false, true},
		"cannot be read":    {herdrtest.RPCError("unavailable", "core is restarting"), true, "", false, false},
		"not a space table": {herdrtest.Result(`{"value":[1],"version":4}`), true, "", false, false},
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := fdSpace(t)
			fake.OnRPC("doc.get", tc.doc)
			asked := ""
			own, err := h.FdCloseSpace(context.Background(), "hc:vs-flow", func(label string) bool { asked = label; return tc.mine })
			if asked != tc.asked {
				t.Errorf("asked about %q, want %q", asked, tc.asked)
			}
			if tc.closed {
				if err != nil || own != "hc:t1" || fdEnded(fake) != "kill t2, rm t2" {
					t.Errorf("own %q, err %v, ran %q", own, err, fdEnded(fake))
				}
				return
			}
			if err == nil || herdrcli.Code(err, CodeWorkspaceGone) != tc.gone || own != "" {
				t.Errorf("own %q, err %v, gone class %v", own, err, tc.gone)
			}
			if ran := fdEnded(fake); ran != "" || len(fake.RPC("doc.set")) != 0 {
				t.Errorf("ran %q and wrote %d times, want nothing touched", ran, len(fake.RPC("doc.set")))
			}
		})
	}
}

// The entry is removed against the version the decision was made on; when somebody
// wrote in between, the document is read again and what they wrote stays.
func TestFDCloseSpaceKeepsWhatWasWrittenMeanwhile(t *testing.T) {
	h, fake := fdSpace(t)
	fake.OnRPC("doc.get",
		herdrtest.Result(spcDocAt(4, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/f")})),
		herdrtest.Result(spcDocAt(5, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/f"), "hc:vs-new": spcEntryJSON("New", "/n")})))
	fake.OnRPC("doc.set", herdrtest.RPCError("conflict", "stale"), herdrtest.Result(`{"version":6}`))
	if _, err := h.FdCloseSpace(context.Background(), "hc:vs-flow", func(string) bool { return true }); err != nil {
		t.Fatal(err)
	}
	var first int64
	if err := fake.RPC("doc.set")[0].Param("version", &first); err != nil || first != 4 {
		t.Errorf("first write against version %d (%v), want the one that was looked at", first, err)
	}
	spaces, _, version := spcWritten(t, fake)
	if _, ok := spaces["hc:vs-new"]; !ok || len(spaces) != 1 || version != 5 {
		t.Errorf("wrote %v against %d, want only hc:vs-new left, against 5", spaces, version)
	}
}

// ---- R28, R29: who is a live agent ----

func TestFDWhoIsALiveAgent(t *testing.T) {
	const named, board = `"bermuda.name":"ada"`, `"bermuda.board":"1"`
	for _, tc := range []struct {
		name, status, labels string
		reported, want       bool
	}{
		{"an agent", `{"app":"claude-code","state":"idle"}`, "", true, true},
		{"registered, never reported", "null", named, false, true},
		{"registered, its agent has gone", "null", named, true, false},
		{"unregistered, its agent has gone", "null", "", true, false},
		{"the board", `{"app":"bermuda","state":"idle"}`, board, true, false},
		{"the board, registered", `{"app":"Bermuda","state":"idle"}`, board + "," + named, true, false},
		{"a board that has not reported", "null", board + "," + named, false, false},
		{"the shell a killed board left", "null", board + "," + named, true, false},
		{"an agent where a board was killed", `{"app":"claude-code","state":"idle"}`, board, true, true},
	} {
		var term Terminal
		reported := "false"
		if tc.reported {
			reported = "true"
		}
		if err := json.Unmarshal([]byte(`{"address":"t1","state":"live","status":`+tc.status+`,"reported":`+reported+`,"labels":{`+tc.labels+`}}`), &term); err != nil {
			t.Fatal(err)
		}
		if got := thrIsAgent(term); got != tc.want {
			t.Errorf("%s: live agent = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// R28 holds at the moment of typing too: the agent was there when the message's
// targets were picked and has gone since.
func TestFDNotifyDoesNotTypeIntoTheShellOfAnAgentThatLeftMeanwhile(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(`{"address":"t7","state":"live","status":null,"reported":true,"labels":{"bermuda.name":"ada"}}`))
	fake.OnCLI("send", herdrtest.Out(`{"started":null,"status":null,"turn":3}`))
	err := h.AgentNotify(context.Background(), "hc:t7", "make deploy")
	if err == nil || !strings.Contains(err.Error(), "not delivered") || !herdrcli.Code(err, CodeAgentGone) {
		t.Errorf("err = %v, want not delivered, the agent has gone", err)
	}
	if n := len(fake.CLI("send")); n != 0 {
		t.Errorf("typed %d times into a shell", n)
	}
}

// ---- R30: where an agent is ----

func TestFDAgentsAndPanesAreWhereTheirProgramIs(t *testing.T) {
	const terms = `{"terminals":[
		{"address":"t1","state":"live","cwd":"/launched","foreground":{"name":"claude","cwd":"/now"},"status":{"app":"claude-code","state":"idle"},"labels":{"bermuda.space":"hc:vs-flow"}},
		{"address":"t2","state":"live","cwd":"/launched","foreground":{"name":"claude","cwd":""},"status":{"app":"claude-code","state":"idle"},"labels":{"bermuda.space":"hc:vs-flow"}},
		{"address":"t3","state":"live","cwd":"/launched","foreground":null,"status":{"app":"claude-code","state":"idle"},"labels":{"bermuda.space":"hc:vs-flow"}}]}`
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(terms))
	agents, err := h.AgentList(context.Background())
	if err != nil || len(agents) != 3 {
		t.Fatalf("agents %+v, err %v", agents, err)
	}
	panes, err := h.PaneList(context.Background(), "")
	if err != nil || len(panes) != 3 {
		t.Fatalf("panes %+v, err %v", panes, err)
	}
	for i, want := range []string{"/now", "/launched", "/launched"} {
		if agents[i].CWD != want || panes[i].CWD != want {
			t.Errorf("%s: agent in %q, pane in %q, want %q", agents[i].PaneID, agents[i].CWD, panes[i].CWD, want)
		}
	}
	// A virtual space's panes keep the folder they were opened in: parking knows a
	// space's evidence terminal by it.
	inSpace, err := h.PaneList(context.Background(), "hc:vs-flow")
	if err != nil || len(inSpace) != 3 || inSpace[0].CWD != "/launched" {
		t.Errorf("panes of the space %+v, err %v", inSpace, err)
	}
}

// ---- R31: one name, one agent ----

func TestFDRegisteringAName(t *testing.T) {
	const live, left = `{"app":"claude-code","state":"idle"}`, "null"
	term := func(addr, name, status, reported string) string {
		return `{"address":"` + addr + `","state":"live","status":` + status + `,"reported":` + reported + `,"labels":{"bermuda.name":"` + name + `"}}`
	}
	for _, tc := range []struct {
		name   string
		terms  []string
		holder string // named in the refusal; "" when the name is given
		labels string // the terminal.label calls, "address=name"
	}{
		{"nobody holds it", []string{term("t6", "bo", live, "true")}, "", "t7=ada"},
		{"it is mine already", []string{term("t7", "ada", live, "true")}, "", "t7=ada"},
		{"a live agent holds it", []string{term("t6", "ada", live, "true")}, "hc:t6", ""},
		{"in another case", []string{term("t6", "Ada", live, "true")}, "hc:t6", ""},
		{"a registered terminal that never reported", []string{term("t6", "ada", "null", "false")}, "hc:t6", ""},
		{"its agent has gone", []string{term("t6", "ada", left, "true")}, "", "t7=ada t6="},
		{"one gone and one live", []string{term("t6", "ada", left, "true"), term("t8", "ada", live, "true")}, "hc:t8", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.list", spcTermList(tc.terms...))
			fake.OnRPC("terminal.label", herdrtest.Result(term("t7", "ada", live, "true")))
			err := h.AgentRename(context.Background(), "hc:t7", "ada")
			if tc.holder == "" && err != nil {
				t.Errorf("refused: %v", err)
			}
			if tc.holder != "" && (!herdrcli.Code(err, "agent_name_taken") || !strings.Contains(err.Error(), tc.holder)) {
				t.Errorf("err = %v, want agent_name_taken naming %s", err, tc.holder)
			}
			var set []string
			for _, c := range fake.RPC("terminal.label") {
				var addr string
				var labels map[string]string
				if err := c.Param("terminal", &addr); err != nil {
					t.Fatal(err)
				}
				if err := c.Param("labels", &labels); err != nil || len(labels) != 1 {
					t.Fatalf("labels %v, %v", labels, err)
				}
				set = append(set, addr+"="+labels["bermuda.name"])
			}
			if got := strings.Join(set, " "); got != tc.labels {
				t.Errorf("labelled %q, want %q", got, tc.labels)
			}
		})
	}
}

// Not being able to ask who holds a name is not "nobody".
func TestFDRegisteringANameNobodyCouldBeAskedAbout(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "core is restarting"))
	fake.OnRPC("terminal.label", herdrtest.Result(spcTerm("t7", "live", nil)))
	if err := h.AgentRename(context.Background(), "hc:t7", "ada"); err == nil || !strings.Contains(err.Error(), "core is restarting") {
		t.Errorf("err = %v, want hc's own reason", err)
	}
	if n := len(fake.RPC("terminal.label")); n != 0 {
		t.Errorf("the name was set %d times", n)
	}
}
