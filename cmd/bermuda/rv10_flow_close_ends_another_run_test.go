package main

import (
	"context"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/runner"
	"github.com/bon5co/bermuda/v3/internal/store"
)

// R15: closing the space of a run a second time "says it is already closed and
// exits 0". The space of a run is that run's: another run of the same flow, at
// work in a space of its own, is not touched by it (S4.2).
//
// The two space ids are the ones the backend hands out, one after the other, for
// two runs of one flow: the first run's space had been closed before the second
// run began, so the record is empty both times.
func TestRV10ClosingAnOldRunsSpaceAgainLeavesTheRunningOneAlone(t *testing.T) {
	for _, flowID := range []string{"heals", "nightly-marketplace-listing-health-report"} {
		t.Run(flowID, func(t *testing.T) {
			s, fake := spcHC(t)
			ctx := context.Background()
			fake.OnRPC("doc.get", spcEmptyDoc())
			fake.OnRPC("doc.set", herdrtest.Result(`{"version":1}`))
			fake.OnCLI("run", herdrtest.Out(`{"address":"t8"}`))
			open := func(runID, outcome string) store.Run {
				ws, _, err := hrdBackend().WorkspaceCreate(ctx, runner.SpaceLabel(flowID), "/w", nil)
				if err != nil {
					t.Fatal(err)
				}
				rec := store.Run{ID: runID, JobID: flowID, Flow: flowID, Outcome: outcome, Space: ws.WorkspaceID, StartedAt: time.Now()}
				if err := s.PutRun(ctx, rec); err != nil {
					t.Fatal(err)
				}
				return rec
			}
			old, current := open("r1", "parked"), open("r2", "running")

			// Now: the record holds r2's space, and the agent of r2's step works in it.
			agent := spcTermJSON("t9", "live", "/w", map[string]string{"bermuda.space": current.Space, "bermuda.run": "r2-fix"})
			fake.OnRPC("doc.get", spcDocWith(2, current.Space, "FLOWS:"+flowID+":second"))
			fake.OnRPC("terminal.list", spcTermsReply())
			fake.OnRPC("terminal.list", spcTermsReply(agent)).Contains(current.Space + `"`)
			fake.OnRPC("terminal.get", herdrtest.Result(agent))
			fake.OnCLI("kill", herdrtest.Out("{}"))
			fake.OnCLI("rm", herdrtest.Out("{}"))
			sets := len(fake.RPC("doc.set"))

			out, err := captureStdout(t, func() error { return flowClose([]string{old.ID}) })
			if k := fake.CLI("kill"); len(k) != 0 {
				t.Errorf("closing r1 ran %q: that is the agent of r2, which is still running", k[0].Line())
			}
			if n := len(fake.RPC("doc.set")) - sets; n != 0 {
				t.Errorf("closing r1 rewrote the record of spaces %d times: r2's space is gone from it", n)
			}
			if err != nil || out != "the space of run r1 is already closed\n" {
				t.Errorf("printed %q, err %v", out, err)
			}
			if t.Failed() {
				t.Logf("r1's space %s, r2's space %s", old.Space, current.Space)
			}
		})
	}
}

// The other way in: "resuming it afterwards opens a fresh space, as it does when a
// space went any other way" (flowClose). It must not move into the space another run
// is working in, which this run would also close when it finishes.
func TestRV10ResumingAfterACloseDoesNotMoveIntoAnotherRunsSpace(t *testing.T) {
	const flowID = "nightly-marketplace-listing-health-report"
	s, fake := spcHC(t)
	ctx := context.Background()
	fake.OnRPC("doc.get", spcEmptyDoc())
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":1}`))
	fake.OnRPC("terminal.list", spcTermsReply())
	fake.OnCLI("run", herdrtest.Out(`{"address":"t8"}`))
	create := func() string {
		ws, _, err := hrdBackend().WorkspaceCreate(ctx, runner.SpaceLabel(flowID), "/w", nil)
		if err != nil {
			t.Fatal(err)
		}
		return ws.WorkspaceID
	}
	closed, current := create(), create()
	fake.OnRPC("doc.get", spcDocWith(2, current, "FLOWS:"+flowID+":second"))

	def := spcFlowDef()
	def.ID = flowID
	rec := store.Run{ID: "r1", JobID: flowID, Flow: flowID, Outcome: "parked", Space: closed, StartedAt: time.Now()}
	captureStderr(t, func() { openFlowSpace(ctx, s, def, &rec, "/w") })
	if rec.Space == current {
		t.Errorf("r1 resumed into %s, the space r2 is working in", rec.Space)
	}
}
