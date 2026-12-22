package runner

import (
	"context"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
)

// RV4: a freshly launched claude in a folder it does not trust yet is "blocked"
// before the first prompt (measured: turn 0, status {"state":"blocked","kind":
// "permission","msg":"trust this folder"}), and hc send refuses a blocked program
// (exit 9, kind "blocked", nothing typed). S3.5 counts blocked as a settled
// status to return, and the runner's word for it is ParkBlocked, "agent waiting on
// human input". Instead the refusal is read as having lost sight of the agent: the
// run holds its slot for the whole timeout and is filed agent_lost.
func TestRV4AgentBlockedBeforeItsFirstPromptParksBlocked(t *testing.T) {
	const runID = "20261222T100400Z-nightly"
	rig := newHCRig(t, runID)
	labels := map[string]string{"bermuda.run": runID}
	blocked := runnerTerm("t5", "live", 0, "blocked", labels)
	rig.fake.OnRPC("terminal.list", herdrtest.Result(runnerList(blocked))).Contains("bermuda.agent")
	rig.fake.OnRPC("terminal.get", herdrtest.Result(blocked))
	rig.fake.OnCLI("send", herdrtest.CLIError("blocked", "t5 is blocked (permission)"))
	job := hcJob()
	job.Timeout = 6 * time.Second

	start := time.Now()
	run, _ := rig.runner.Execute(context.Background(), job, runID)
	took := time.Since(start)
	if run.Outcome != OutcomeParked || run.ParkReason != ParkBlocked {
		t.Errorf("outcome %q/%q, want parked/blocked: the agent is sitting at a dialog", run.Outcome, run.ParkReason)
	}
	if took >= job.Timeout {
		t.Errorf("the run held on for its whole %s budget (%s) for an agent that can only be unblocked by a person", job.Timeout, took.Round(100*time.Millisecond))
	}
}
