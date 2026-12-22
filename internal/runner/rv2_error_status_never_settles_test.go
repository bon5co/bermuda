package runner

import (
	"context"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// RV2: hc has a fifth agent state, "error" (hc schema, Status.state: "idle,
// working, done, blocked or error"), and claude reports it when a turn ends on an
// API error (measured: turn 1, status {"state":"error","msg":"API Error: ..."}).
// The turn is over, but the backend reads it as unknown and never settles. A job
// without a timeout then never returns (R8: timeout 0 waits on ctx only) and
// holds its slot forever.
func TestRV2AgentWhoseTurnEndedInErrorSettlesTheWait(t *testing.T) {
	const runID = "20261222T100100Z-nightly"
	rig := newHCRig(t, runID)
	labels := map[string]string{"bermuda.run": runID}
	rig.fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(runnerTerm("t5", "live", 0, "idle", labels)), // turn T = 0, before the send
		herdrtest.Result(runnerTerm("t5", "live", 0, "working", labels)),
		herdrtest.Result(runnerTerm("t5", "live", 1, "error", labels)), // the turn is over
	)...)
	rig.fake.OnCLI("wait", herdrtest.Out(`{"ended":true,"status":"error"}`))

	// No timeout: only ctx could end the wait. Ten seconds is far past the turn.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	status, err := rig.runner.Herdr.AgentPrompt(ctx, "hc:t5", "go", 0)
	if ctx.Err() != nil {
		t.Fatalf("AgentPrompt was still waiting after %s on an agent whose turn had ended in error (status %q, err %v)",
			time.Since(start).Round(time.Second), status, err)
	}
	if err != nil {
		t.Fatalf("AgentPrompt: %v", err)
	}
}

// The same through a whole run: the account is out of quota, so the turn ends in
// error at once. On the TUI that agent is idle and the run is parked no_result
// with the refusal in its note; on hc it must not be a timeout.
func TestRV2QuotaRefusalIsNotParkedAsATimeout(t *testing.T) {
	const runID = "20261222T100200Z-nightly"
	rig := newHCRig(t, runID)
	labels := map[string]string{"bermuda.run": runID}
	rig.fake.OnRPC("terminal.list", herdrtest.Replies(
		herdrtest.Result(runnerList(runnerTerm("t5", "live", 0, "idle", labels))),
		herdrtest.Result(runnerList(runnerTerm("t5", "live", 1, "error", labels))))...).Contains("bermuda.agent")
	rig.fake.OnRPC("terminal.get", herdrtest.Result(runnerTerm("t5", "live", 1, "error", labels)))
	rig.fake.OnCLI("wait", herdrtest.Out(`{"ended":true,"status":"error"}`))
	rig.fake.OnCLI("read", herdrtest.Out("You've hit your weekly limit · resets 2pm (Asia/Tokyo) /upgrade"))
	job := hcJob()
	job.Timeout = 3 * time.Second

	run, _ := rig.runner.Execute(context.Background(), job, runID)
	if run.ParkReason == ParkTimeout {
		t.Errorf("parked %q with status %q, note %q; the turn ended in error, so want no_result and the quota refusal in the note",
			run.ParkReason, run.Status, run.Note())
	}
	if run.Status == herdrcli.StatusWorking {
		t.Errorf("status %q for an agent that stopped", run.Status)
	}
}
