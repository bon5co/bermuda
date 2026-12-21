package main

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v3/internal/flow"
	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/runner"
	"github.com/bon5co/bermuda/v3/internal/store"
)

// Flow spaces on herdr-core (S4.1-S4.4), from openFlowSpace / parkFlowSpace /
// closeFlowSpace down to the stand-in hc. A space under hc is a record in the
// bermuda-spaces document and the terminals labelled with it; none of these
// tests reaches a real core.

// spcHC puts the process on the hc backend with a fake hc, with the store and
// state directory flowStore makes.
func spcHC(t *testing.T) (*store.Store, *herdrtest.Fake) {
	t.Helper()
	s := flowStore(t)
	hrdIsolate(t)
	t.Setenv("BERMUDA_HERDR", "hc")
	t.Setenv("HC_TERMINAL_ID", "")
	t.Setenv("SHELL", "/bin/zsh")
	fake := herdrtest.NewHC(t).Use("BERMUDA_HC_BIN")
	return s, fake
}

func spcEmptyDoc() herdrtest.Reply { return herdrtest.Result(`{"value":null,"version":0}`) }

func spcDocWith(version int, id, label string) herdrtest.Reply {
	b, _ := json.Marshal(map[string]any{
		"value":   map[string]any{"spaces": map[string]any{id: map[string]string{"label": label, "cwd": "/w", "created": "2026-12-21T00:00:00Z"}}},
		"version": version,
	})
	return herdrtest.Result(string(b))
}

// spcWrittenLabel is the label of id in the last doc.set.
func spcWrittenLabel(t *testing.T, f *herdrtest.Fake, id string) string {
	t.Helper()
	sets := f.RPC("doc.set")
	if len(sets) == 0 {
		t.Fatal("doc.set was not called")
	}
	var v struct {
		Spaces map[string]struct {
			Label string `json:"label"`
		} `json:"spaces"`
	}
	var raw json.RawMessage
	if err := sets[len(sets)-1].Param("value", &raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	e, ok := v.Spaces[id]
	if !ok {
		t.Fatalf("doc.set wrote no entry for %s: %s", id, raw)
	}
	return e.Label
}

func spcFlowDef() flow.Flow {
	return flow.Flow{ID: "heals", Steps: []store.Step{{ID: "implement", Run: "true"}, {ID: "verify", Run: "false"}}}
}

func spcThreadOf(t *testing.T, s *store.Store, workspaceID string) store.Thread {
	t.Helper()
	ths, err := s.Threads(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, th := range ths {
		if th.WorkspaceID == workspaceID {
			return th
		}
	}
	t.Fatalf("no thread for %s among %+v", workspaceID, ths)
	return store.Thread{}
}

// S4.1, S4.3: a flow run's space is a virtual one, its root terminal is the root
// tab, and the space has a thread whose label is the space's.
func TestOpenFlowSpaceOnHCMakesAVirtualSpaceWithAThread(t *testing.T) {
	s, fake := spcHC(t)
	fake.OnRPC("doc.get", spcEmptyDoc())
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":1}`))
	fake.OnCLI("run", herdrtest.Out(`{"address":"t5"}`))

	rec := store.Run{ID: "20261221T000000Z-heals", JobID: "heals", Flow: "heals"}
	space := openFlowSpace(context.Background(), s, spcFlowDef(), &rec, "/w")
	if space == nil {
		t.Fatal("no space")
	}
	if !strings.HasPrefix(space.WorkspaceID, "hc:vs-flows-heals-") {
		t.Errorf("space id %q, want hc:vs-<slug of the label>", space.WorkspaceID)
	}
	if !strings.HasPrefix(space.Label, "FLOWS:heals:") {
		t.Errorf("label %q", space.Label)
	}
	if space.RootTabID != "hc:t5" {
		t.Errorf("root tab %q, want hc:t5", space.RootTabID)
	}
	if rec.Space != space.WorkspaceID || rec.Thread == "" || rec.Thread != space.Thread {
		t.Errorf("run record space %q thread %q; space %+v", rec.Space, rec.Thread, space)
	}
	th := spcThreadOf(t, s, space.WorkspaceID)
	if th.ID != space.Thread || !strings.Contains(th.About, space.Label) {
		t.Errorf("thread %+v does not carry the space's label %q", th, space.Label)
	}
	if got := spcWrittenLabel(t, fake, space.WorkspaceID); got != space.Label {
		t.Errorf("the document's label %q differs from the space's %q", got, space.Label)
	}
	args := fake.CLI("run")[0].Args
	if !strings.Contains(strings.Join(args, " "), "--label bermuda.space="+space.WorkspaceID+" --label bermuda.owned=1") {
		t.Errorf("root terminal args %q", args)
	}
}

// A resumed run lands in the space it recorded, and the verdict the park gave its
// name comes off — in the document, the one place the name lives under hc.
func TestOpenFlowSpaceOnHCResumeReusesTheSpaceAndRestoresItsName(t *testing.T) {
	s, fake := spcHC(t)
	const id = "hc:vs-flows-heals-abc123"
	base := "FLOWS:heals:abc123"
	fake.OnRPC("doc.get", spcDocWith(7, id, runner.LabelParked(base, "verify", runner.ParkStepFailed)))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":8}`))

	rec := store.Run{ID: "r1", JobID: "heals", Flow: "heals", Space: id}
	space := openFlowSpace(context.Background(), s, spcFlowDef(), &rec, "/w")
	if space == nil || space.WorkspaceID != id || space.Label != base {
		t.Fatalf("space = %+v, want %s labelled %q", space, id, base)
	}
	if got := spcWrittenLabel(t, fake, id); got != base {
		t.Errorf("the document's label is %q, want the park verdict removed (%q)", got, base)
	}
	if len(fake.CLI("run")) != 0 {
		t.Error("a resume must not start a new root terminal")
	}
	if rec.Thread == "" || spcThreadOf(t, s, id).ID != rec.Thread {
		t.Errorf("thread %q not recorded for the resumed space", rec.Thread)
	}
}

func TestOpenFlowSpaceOnHCResumeOfASpaceThatIsGoneOpensANewOne(t *testing.T) {
	s, fake := spcHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":{"spaces":{}},"version":3}`))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":4}`))
	fake.OnCLI("run", herdrtest.Out(`{"address":"t6"}`))
	rec := store.Run{ID: "r1", JobID: "heals", Flow: "heals", Space: "hc:vs-flows-heals-old000", Thread: "old-thread"}
	space := openFlowSpace(context.Background(), s, spcFlowDef(), &rec, "/w")
	if space == nil || space.WorkspaceID == "hc:vs-flows-heals-old000" || !strings.HasPrefix(space.WorkspaceID, "hc:vs-") {
		t.Fatalf("space = %+v, want a new virtual space", space)
	}
	if rec.Space != space.WorkspaceID {
		t.Errorf("the record still names %q", rec.Space)
	}
}

// Not being able to create the space degrades the flow to no space and no
// thread, exactly as with the TUI.
func TestOpenFlowSpaceOnHCWhenTheCoreCannotWriteIsNoSpace(t *testing.T) {
	s, fake := spcHC(t)
	fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "restarting"))
	rec := store.Run{ID: "r1", JobID: "heals", Flow: "heals"}
	if space := openFlowSpace(context.Background(), s, spcFlowDef(), &rec, "/w"); space != nil {
		t.Errorf("space = %+v, want nil", space)
	}
	if rec.Space != "" || rec.Thread != "" {
		t.Errorf("record %q %q should be empty", rec.Space, rec.Thread)
	}
}

// S4.4: parking relabels with the text the TUI path uses, keeps the terminals
// and the entry, lands an owned evidence tab, and reaps the root tab.
func TestParkFlowSpaceOnHCRelabelsLikeTheTUIAndKeepsTheSpace(t *testing.T) {
	s, fake := spcHC(t)
	const id = "hc:vs-flows-heals-abc123"
	base := "FLOWS:heals:abc123"
	wr := &runner.FlowRun{RunID: "r1", Outcome: runner.OutcomeParked, ParkReason: runner.ParkStepFailed, StoppedAt: "verify", Total: 2}

	// What the TUI path does with the same inputs.
	tui := withKeeper(t)
	tuiSpace := &runner.FlowSpace{WorkspaceID: "w7", Label: base}
	parkFlowSpace(context.Background(), s, tuiSpace, spcFlowDef(), store.Run{ID: "r1", RunDir: t.TempDir()}, wr)
	if len(tui.renamed) != 1 {
		t.Fatalf("tui renames: %v", tui.renamed)
	}
	tuiLabel := strings.TrimPrefix(tui.renamed[0], "w7=")
	keeper = func() spaceKeeper { return hrdBackend() }

	fake.OnRPC("doc.get", spcDocWith(2, id, base))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":3}`))
	own := map[string]string{"bermuda.space": id, "bermuda.owned": "1"}
	fake.OnRPC("terminal.list", herdrtest.Replies(
		spcTermsReply(spcTermJSON("t5", "live", "/x", own)),
		spcTermsReply(spcTermJSON("t5", "live", "/x", own), spcTermJSON("t8", "live", "/runs/r1", own)),
	)...)
	fake.OnRPC("terminal.get", herdrtest.Result(spcTermJSON("t5", "live", "/x", own)))
	fake.OnCLI("run", herdrtest.Out(`{"address":"t8"}`))
	fake.OnCLI("kill", herdrtest.Out("{}"))
	fake.OnCLI("rm", herdrtest.Out("{}"))

	space := &runner.FlowSpace{WorkspaceID: id, Label: base, RootTabID: "hc:t5"}
	rec := store.Run{ID: "r1", RunDir: "/runs/r1"}
	parkFlowSpace(context.Background(), s, space, spcFlowDef(), rec, wr)

	if got := spcWrittenLabel(t, fake, id); got != tuiLabel || got != runner.LabelParked(base, "verify", runner.ParkStepFailed) {
		t.Errorf("hc label %q, tui label %q", got, tuiLabel)
	}
	// The evidence tab: owned, in the space, titled for the verdict, in the run dir.
	args := strings.Join(fake.CLI("run")[0].Args, " ")
	for _, want := range []string{"--cwd /runs/r1", "--label bermuda.space=" + id, "--label bermuda.owned=1",
		"--label bermuda.title=" + parkedTabLabel("verify", runner.ParkStepFailed), "BERMUDA_RUN_DIR=/runs/r1", "BERMUDA_RUN_ID=r1"} {
		if !strings.Contains(args, want) {
			t.Errorf("evidence tab args %q lack %q", args, want)
		}
	}
	// The root tab went, and nothing else.
	kills := fake.CLI("kill")
	if len(kills) != 1 || kills[0].Args[1] != "t5" {
		t.Errorf("kills = %v, want only the root terminal t5", kills)
	}
	if space.RootTabID != "" {
		t.Errorf("RootTabID = %q after the reap", space.RootTabID)
	}
	// The entry stays: a parked space is kept for a human.
	if n := len(fake.RPC("doc.set")); n != 1 {
		t.Errorf("doc.set called %d times, want only the rename", n)
	}
}

// close_on_park, and a clean finish, close the space for real: every owned
// terminal in it goes, then the entry.
func TestCloseFlowSpaceOnHCRemovesTheTerminalsAndTheEntry(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(s *store.Store, space *runner.FlowSpace)
	}{
		{"finished", func(s *store.Store, space *runner.FlowSpace) {
			closeFlowSpace(context.Background(), s, space, spcFlowDef(), store.Run{ID: "r1", JobID: "heals"},
				&runner.FlowRun{RunID: "r1", Outcome: runner.OutcomeDone})
		}},
		{"close_on_park", func(s *store.Store, space *runner.FlowSpace) {
			def := spcFlowDef()
			def.CloseOnPark = true
			parkFlowSpace(context.Background(), s, space, def, store.Run{ID: "r1", JobID: "heals"},
				&runner.FlowRun{RunID: "r1", Outcome: runner.OutcomeParked, ParkReason: runner.ParkStepFailed, StoppedAt: "verify"})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, fake := spcHC(t)
			keeper = func() spaceKeeper { return hrdBackend() }
			t.Cleanup(func() { keeper = func() spaceKeeper { return hrdBackend() } })
			const id = "hc:vs-flows-heals-abc123"
			own := map[string]string{"bermuda.space": id, "bermuda.owned": "1"}
			run := map[string]string{"bermuda.space": id, "bermuda.run": "r1"}
			fake.OnRPC("terminal.list", herdrtest.Result(`{"terminals":[`+
				spcTermJSON("t5", "live", "/x", own)+","+spcTermJSON("t6", "finished", "/x", run)+"]}"))
			fake.OnRPC("terminal.get", herdrtest.Result(spcTermJSON("t5", "live", "/x", own))).Contains("t5")
			fake.OnRPC("terminal.get", herdrtest.Result(spcTermJSON("t6", "finished", "/x", run))).Contains("t6")
			fake.OnCLI("kill", herdrtest.Out("{}"))
			fake.OnCLI("rm", herdrtest.Out("{}"))
			fake.OnRPC("doc.get", spcDocWith(2, id, "FLOWS:heals:abc123"))
			fake.OnRPC("doc.set", herdrtest.Result(`{"version":3}`))

			th, err := s.EnsureWorkspaceThread(context.Background(), id, "FLOWS:heals:abc123")
			if err != nil {
				t.Fatal(err)
			}
			tc.run(s, &runner.FlowSpace{WorkspaceID: id, Label: "FLOWS:heals:abc123", Thread: th.ID})

			if len(fake.CLI("kill")) != 1 || len(fake.CLI("rm")) != 2 {
				t.Errorf("kill %d rm %d, want 1 and 2 (the finished one is only removed)", len(fake.CLI("kill")), len(fake.CLI("rm")))
			}
			var raw json.RawMessage
			if err := fake.RPC("doc.set")[0].Param("value", &raw); err != nil || strings.Contains(string(raw), id) {
				t.Errorf("the entry is still in the document: %s (%v)", raw, err)
			}
		})
	}
}

// A close the core refuses is reported, not swallowed into a finished run.
func TestCloseFlowSpaceOnHCStillClosesTheThreadWhenTheSpaceWillNotGo(t *testing.T) {
	s, fake := spcHC(t)
	keeper = func() spaceKeeper { return hrdBackend() }
	const id = "hc:vs-flows-heals-abc123"
	own := map[string]string{"bermuda.space": id, "bermuda.owned": "1"}
	fake.OnRPC("terminal.list", herdrtest.Result(`{"terminals":[`+spcTermJSON("t5", "live", "/x", own)+"]}"))
	fake.OnRPC("terminal.get", herdrtest.Result(spcTermJSON("t5", "live", "/x", own)))
	fake.OnCLI("kill", herdrtest.CLIError("unavailable", "busy"))
	th, err := s.EnsureWorkspaceThread(context.Background(), id, "FLOWS:heals:abc123")
	if err != nil {
		t.Fatal(err)
	}
	closeFlowSpace(context.Background(), s, &runner.FlowSpace{WorkspaceID: id, Label: "x", Thread: th.ID}, spcFlowDef(),
		store.Run{ID: "r1", JobID: "heals"}, &runner.FlowRun{RunID: "r1", Outcome: runner.OutcomeDone})
	if len(fake.RPC("doc.set")) != 0 {
		t.Error("the entry was deleted although its terminal is still there")
	}
}

func spcTermJSON(addr, state, cwd string, labels map[string]string) string {
	b, _ := json.Marshal(map[string]any{"address": addr, "state": state, "cwd": cwd, "labels": labels, "status": nil})
	return string(b)
}

func spcTermsReply(terms ...string) herdrtest.Reply {
	return herdrtest.Result(`{"hidden_finished":0,"machines":[],"terminals":[` + strings.Join(terms, ",") + "]}")
}

var _ = reflect.DeepEqual
