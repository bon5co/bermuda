package herdr

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// feTerm is a terminal with a parent; labels "" for none, else "space" for one of the
// space's own.
func feTerm(addr, parent string, inSpace bool) string {
	labels := `{}`
	if inSpace {
		labels = `{"bermuda.space":"hc:vs-flow","bermuda.owned":"1"}`
	}
	return `{"address":"` + addr + `","state":"live","parent":"` + parent + `","labels":` + labels + `,"status":null}`
}

// ---- R36: what a close must leave to a process that outlives it ----

func TestFECloseSpaceSparesWhatTheCallerWasStartedFrom(t *testing.T) {
	for name, tc := range map[string]struct {
		self  string
		terms []string // all of hc's; those of the space are listed first when asked for it
		own   string
		ended string
	}{
		"in a child of one of them": {"t9",
			[]string{feTerm("t7", "", true), feTerm("t8", "", true), feTerm("t9", "t8", false)},
			"hc:t8", "kill t7, rm t7"},
		"three deep, a stranger in between": {"t9",
			[]string{feTerm("t6", "", true), feTerm("t7", "t6", true), feTerm("t8", "t7", false), feTerm("t9", "t8", true), feTerm("t5", "t6", true)},
			"hc:t9 hc:t7 hc:t6", "kill t5, rm t5"},
		"started from outside the space": {"t9",
			[]string{feTerm("t1", "", false), feTerm("t8", "t9", true), feTerm("t9", "t1", false)},
			"", "kill t8, rm t8"},
		"parents that go in a circle": {"t9",
			[]string{feTerm("t7", "", true), feTerm("t8", "t9", true), feTerm("t9", "t8", false)},
			"hc:t8", "kill t7, rm t7"},
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := fdSpace(t)
			t.Setenv("HC_TERMINAL_ID", tc.self)
			var inSpace []string
			for _, term := range tc.terms {
				if strings.Contains(term, "vs-flow") {
					inSpace = append(inSpace, term)
				}
				addr := term[len(`{"address":`):strings.Index(term, ",")]
				fake.OnRPC("terminal.get", herdrtest.Result(term)).Contains(addr)
			}
			fake.OnRPC("terminal.list", spcTermList(tc.terms...))
			fake.OnRPC("terminal.list", spcTermList(inSpace...)).Contains("vs-flow")

			own, err := h.FdCloseSpace(context.Background(), "hc:vs-flow", nil)
			if err != nil || own != tc.own {
				t.Errorf("own %q, err %v, want %q", own, err, tc.own)
			}
			if got := fdEnded(fake); got != tc.ended {
				t.Errorf("ran %q, want %q", got, tc.ended)
			}
			if spaces, _, _ := spcWritten(t, fake); len(spaces) != 0 {
				t.Errorf("spaces = %v, want the entry gone", spaces)
			}
		})
	}
}

// Without knowing what this process hangs on, any of them may be what ends it.
func TestFECloseSpaceEndsNothingWhenItCannotTellWhereItRuns(t *testing.T) {
	h, fake := fdSpace(t)
	fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "core is restarting"))
	fake.OnRPC("terminal.list", spcTermList(feTerm("t8", "", true))).Contains("vs-flow")
	own, err := h.FdCloseSpace(context.Background(), "hc:vs-flow", nil)
	if err == nil || !strings.Contains(err.Error(), "core is restarting") || own != "" {
		t.Errorf("own %q, err %v, want hc's reason", own, err)
	}
	if ran := fdEnded(fake); ran != "" || len(fake.RPC("doc.set")) != 0 {
		t.Errorf("ran %q and wrote %d times, want nothing touched", ran, len(fake.RPC("doc.set")))
	}
}

// WorkspaceClose has no caller to hand them to: it ends them itself, last.
func TestFEWorkspaceCloseEndsItsOwnLineageLast(t *testing.T) {
	h, fake := fdSpace(t)
	t.Setenv("HC_TERMINAL_ID", "t9")
	terms := []string{feTerm("t8", "", true), feTerm("t9", "t8", true), feTerm("t7", "", true)}
	for i, addr := range []string{`"t8"`, `"t9"`, `"t7"`} {
		fake.OnRPC("terminal.get", herdrtest.Result(terms[i])).Contains(addr)
	}
	fake.OnRPC("terminal.list", spcTermList(terms...))
	if err := h.WorkspaceClose(context.Background(), "hc:vs-flow"); err != nil {
		t.Fatal(err)
	}
	if got := fdEnded(fake); got != "kill t7, rm t7, kill t9, rm t9, kill t8, rm t8" {
		t.Errorf("ran %q", got)
	}
}

// ---- R35: whose terminal an earlier attempt's is ----

func TestFEEarlierFindsOnlyTheRunsOwnLiveTerminal(t *testing.T) {
	term := func(addr, state, run, agent string) string {
		return spcTerm(addr, state, map[string]string{"bermuda.run": run, "bermuda.agent": agent})
	}
	for name, tc := range map[string]struct {
		terms []string
		want  string
	}{
		"none":                {nil, ""},
		"its own":             {[]string{term("t5", "live", "r1-ask", "bm-ask")}, "hc:t5"},
		"another run's":       {[]string{term("t5", "live", "r0-ask", "bm-ask")}, ""},
		"another agent's":     {[]string{term("t5", "live", "r1-ask", "bm-other")}, ""},
		"finished, then live": {[]string{term("t5", "finished", "r1-ask", "bm-ask"), term("t6", "live", "r1-ask", "bm-ask")}, "hc:t6"},
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.list", spcTermList(tc.terms...))
			got, err := h.FeEarlier(context.Background(), "r1-ask", "bm-ask")
			if err != nil || (got == nil) != (tc.want == "") || (got != nil && got.ID() != tc.want) {
				t.Errorf("got %+v, err %v, want %q", got, err, tc.want)
			}
			var labels map[string]string
			if err := fake.RPC("terminal.list")[0].Param("labels", &labels); err != nil ||
				!reflect.DeepEqual(labels, map[string]string{"bermuda.run": "r1-ask", "bermuda.agent": "bm-ask"}) {
				t.Errorf("asked for %v (%v)", labels, err)
			}
		})
	}
}

// ---- R37, in the one other place that looks for a set time ----

// The look for the terminal of a launch that was cut is made again when the first one
// hangs, although that one alone took longer than looks are started for.
func TestFELaunchIsLookedForAgainAfterALookThatHung(t *testing.T) {
	old := faLaunchLookFor
	faLaunchLookFor = 300 * time.Millisecond
	t.Cleanup(func() { faLaunchLookFor = old })
	h, fake := fastHC(t)
	h.CallTimeout = 600 * time.Millisecond
	spec := runSpec()
	fake.OnRPC("terminal.list", herdrtest.Result(runList()))
	fake.OnCLI("run", herdrtest.Hang())
	fake.OnRPC("terminal.get", herdrtest.Hang(),
		herdrtest.Result(runTerm("t17", "live", 0, "", map[string]string{LabelRun: spec.RunID, LabelAgent: spec.AgentName})))
	got, err := h.Launch(context.Background(), spec)
	if err == nil || herdrcli.Code(err, CodeAgentGone) || got == nil || got.TabID != "hc:t17" {
		t.Errorf("Launch = %+v, %v, want hc:t17 with the launch's error", got, err)
	}
}
