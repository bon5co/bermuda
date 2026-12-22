package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/runner"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// "bermuda flow close" (R15): a virtual space has no window to close, so the
// acknowledgement of a parked run is a command.

const fbSpaceID = "hc:vs-flows-heals-abc123"

// fbParkedRow stores a flow run with its space's thread open, and returns it.
func fbParkedRow(t *testing.T, s *store.Store, space, outcome string) store.Run {
	t.Helper()
	ctx := context.Background()
	rec := store.Run{ID: "r1", JobID: "heals", Flow: "heals", Outcome: outcome, Space: space, StartedAt: time.Now()}
	if outcome == "parked" {
		rec.ParkReason = "step_failed"
	}
	if space != "" {
		th, err := s.EnsureWorkspaceThread(ctx, space, "FLOWS:heals:abc123")
		if err != nil {
			t.Fatal(err)
		}
		rec.Thread = th.ID
	}
	if err := s.PutRun(ctx, rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

// fbHCSpace scripts an hc whose only virtual space is fbSpaceID, holding one
// evidence terminal; the entry is gone once it has been written away.
func fbHCSpace(fake *herdrtest.Fake) {
	own := map[string]string{"bermuda.space": fbSpaceID, "bermuda.owned": "1"}
	fake.OnRPC("terminal.list", spcTermsReply(spcTermJSON("t8", "live", "/runs/r1", own)), spcTermsReply())
	fake.OnRPC("terminal.get", herdrtest.Result(spcTermJSON("t8", "live", "/runs/r1", own)))
	fake.OnCLI("kill", herdrtest.Out("{}"))
	fake.OnCLI("rm", herdrtest.Out("{}"))
	fake.OnRPC("doc.get", spcDocWith(2, fbSpaceID, "FLOWS:heals:abc123"), herdrtest.Result(`{"value":{"spaces":{}},"version":3}`))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":3}`))
}

func fbThreadOpen(t *testing.T, s *store.Store, space string) bool {
	t.Helper()
	th, err := s.ThreadForWorkspace(context.Background(), space)
	if err != nil {
		t.Fatal(err)
	}
	return th != nil
}

func TestFBFlowCloseOnHCClosesTheSpaceOnceAndSaysSoAfter(t *testing.T) {
	s, fake := spcHC(t)
	fbHCSpace(fake)
	before := fbParkedRow(t, s, fbSpaceID, "parked")

	out, err := captureStdout(t, func() error { return flowCmd([]string{"close", "r1"}) })
	if err != nil || out != "closed the space of run r1\n" {
		t.Fatalf("printed %q, err %v", out, err)
	}
	if k := fake.CLI("kill"); len(k) != 1 || k[0].Args[1] != "t8" || len(fake.CLI("rm")) != 1 {
		t.Errorf("kill %v, rm %v, want the evidence terminal ended and removed", k, fake.CLI("rm"))
	}
	if n := len(fake.RPC("doc.set")); n != 1 {
		t.Errorf("the entry was written %d times, want its removal", n)
	}
	if fbThreadOpen(t, s, fbSpaceID) {
		t.Error("the space's thread is still open")
	}
	after, err := s.Run(context.Background(), "r1")
	if err != nil || after.Outcome != "parked" || after.ParkReason != before.ParkReason || after.Space != before.Space {
		t.Errorf("run is now %+v (%v): closing the space does not change the verdict", after, err)
	}

	out, err = captureStdout(t, func() error { return flowCmd([]string{"close", "r1"}) })
	if err != nil || out != "the space of run r1 is already closed\n" {
		t.Errorf("the second close printed %q, err %v", out, err)
	}
}

func TestFBFlowCloseOnTheTUIClosesTheWorkspace(t *testing.T) {
	s := flowStore(t)
	hrdIsolate(t)
	fake := herdrtest.NewHerdr(t).Use("HERDR_BIN_PATH")
	fake.OnCLI("workspace get w7", herdrtest.Out(`{"id":"1","result":{"workspace":{"workspace_id":"w7","label":"FLOWS:heals:abc123"}}}`))
	fake.OnCLI("workspace close w7", herdrtest.Out(`{"id":"1","result":{}}`),
		herdrtest.OutExit(`{"id":"1","error":{"code":"workspace_not_found","message":"workspace w7 not found"}}`, 1))
	fbParkedRow(t, s, "w7", "parked")

	for _, want := range []string{"closed the space of run r1\n", "the space of run r1 is already closed\n"} {
		out, err := captureStdout(t, func() error { return flowClose([]string{"r1"}) })
		if err != nil || out != want {
			t.Errorf("printed %q, err %v, want %q", out, err, want)
		}
	}
	if fbThreadOpen(t, s, "w7") {
		t.Error("the space's thread is still open")
	}
}

func TestFBFlowCloseRefusals(t *testing.T) {
	for _, tc := range []struct {
		name string
		row  func(t *testing.T, s *store.Store)
		argv []string
		want string
	}{
		{"running", func(t *testing.T, s *store.Store) { fbParkedRow(t, s, fbSpaceID, "running") }, []string{"r1"}, "still running"},
		{"not a flow", func(t *testing.T, s *store.Store) {
			if err := s.PutRun(context.Background(), store.Run{ID: "r1", JobID: "j", Outcome: "parked", StartedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
		}, []string{"r1"}, "not a flow run"},
		{"the other backend's space", func(t *testing.T, s *store.Store) { fbParkedRow(t, s, "w7", "parked") }, []string{"r1"}, "BERMUDA_HERDR=tui bermuda flow close r1"},
		{"no such run", func(*testing.T, *store.Store) {}, []string{"r1"}, "r1"},
		{"no run named", func(*testing.T, *store.Store) {}, nil, "usage: bermuda flow close <run>"},
		{"a flag", func(*testing.T, *store.Store) {}, []string{"--help"}, "usage: bermuda flow close <run>"},
		{"two runs", func(*testing.T, *store.Store) {}, []string{"r1", "r2"}, "usage: bermuda flow close <run>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, fake := spcHC(t)
			fbHCSpace(fake)
			tc.row(t, s)
			out, err := captureStdout(t, func() error { return flowClose(tc.argv) })
			if err == nil || !strings.Contains(err.Error(), tc.want) || out != "" {
				t.Errorf("printed %q, err %v, want an error saying %q", out, err, tc.want)
			}
			if n := len(fake.Calls()); n != 0 {
				t.Errorf("hc was asked %d things by a refused close", n)
			}
		})
	}
}

// A close that did not happen is an error, never "closed" and never "already
// closed", and the run can be closed again.
func TestFBFlowCloseReportsASpaceThatWillNotGo(t *testing.T) {
	s, fake := spcHC(t)
	fbHCSpace(fake)
	fake.OnRPC("terminal.list", herdrtest.RPCError("unavailable", "core is restarting"))
	fbParkedRow(t, s, fbSpaceID, "parked")
	out, err := captureStdout(t, func() error { return flowClose([]string{"r1"}) })
	if err == nil || !strings.Contains(err.Error(), "core is restarting") || out != "" {
		t.Errorf("printed %q, err %v", out, err)
	}
	if !fbThreadOpen(t, s, fbSpaceID) {
		t.Error("the thread was closed although the space is still there: a resume would have nowhere to write")
	}

	var buf bytes.Buffer
	down := herdr.Down(errors.New("no herdr found"))
	if err := fbCloseRunSpace(context.Background(), s, down, store.Run{ID: "r1", Space: fbSpaceID}, &buf); err == nil ||
		!strings.Contains(err.Error(), "no herdr found") {
		t.Errorf("with no herdr at all: %v, want its own reason", err)
	}
}

// A run whose space could not be opened has nothing to acknowledge.
func TestFBFlowCloseOfARunWithNoSpace(t *testing.T) {
	s, fake := spcHC(t)
	fbParkedRow(t, s, "", "parked")
	out, err := captureStdout(t, func() error { return flowClose([]string{"r1"}) })
	if err != nil || !strings.Contains(out, "nothing to close") || len(fake.Calls()) != 0 {
		t.Errorf("printed %q, err %v, %d calls", out, err, len(fake.Calls()))
	}
}

// The park message says what to do about it: the command under hc, and the text it
// always was under the TUI.
func TestFBParkMessageNamesWhatClosesTheSpace(t *testing.T) {
	wr := &runner.FlowRun{RunID: "r1", Outcome: runner.OutcomeParked, ParkReason: runner.ParkStepFailed, StoppedAt: "verify", Total: 2}
	for id, want := range map[string]string{
		"w7": "bermuda: this run parked and its space is still open — close the space to acknowledge it.\n" +
			"  bermuda flow status r1\n",
		fbSpaceID: "bermuda: this run parked and its space is still open — acknowledge it with: bermuda flow close r1\n" +
			"  bermuda flow status r1\n",
	} {
		s := flowStore(t)
		withKeeper(t)
		got := captureStderr(t, func() {
			parkFlowSpace(context.Background(), s, &runner.FlowSpace{WorkspaceID: id, Label: "FLOWS:heals:abc123"},
				spcFlowDef(), store.Run{ID: "r1"}, wr)
		})
		if got != want {
			t.Errorf("%s: printed %q, want %q", id, got, want)
		}
	}
}

func TestFBFlowStatusNamesWhatClosesTheSpace(t *testing.T) {
	for id, want := range map[string]string{
		"w7":      "w7 (close it to acknowledge this run)",
		fbSpaceID: fbSpaceID + " (bermuda flow close r1 to acknowledge this run)",
	} {
		s := flowStore(t)
		fbParkedRow(t, s, id, "parked")
		if err := s.SeedRunSteps(context.Background(), "r1", spcFlowDef().Steps); err != nil {
			t.Fatal(err)
		}
		out, err := captureStdout(t, func() error { return flowStatus([]string{"r1"}) })
		if err != nil || !strings.Contains(out, want) {
			t.Errorf("%s: err %v, printed\n%s\nwant a line with %q", id, err, out, want)
		}
	}
}

func TestFBFlowCloseIsInTheHelp(t *testing.T) {
	if got := captureStderr(t, usage); !strings.Contains(got, "bermuda flow close <run>") {
		t.Error("the usage text does not list flow close")
	}
	if err := flowCmd(nil); err == nil || !strings.Contains(err.Error(), "close") {
		t.Errorf("flow's own usage: %v", err)
	}
}
