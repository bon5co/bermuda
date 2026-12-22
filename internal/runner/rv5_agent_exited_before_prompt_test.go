package runner

import (
	"context"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
)

// RV5: the agent's program ended before the first prompt: its binary is not on the
// core's PATH ("env K=V... codex" exits 127, so hc run itself succeeds), or it
// crashed at start. hc send answers kind "finished" (measured, exit 11). S3.6: a
// finished terminal is StatusDone, "not an error, so watchIdle ends"; nothing can
// write result.json any more. The run must end now. On the TUI "agent start" fails
// the run within the start timeout; here it is held for the job's whole timeout
// (15 minutes when it has none) and filed as agent_lost.
func TestRV5AgentThatExitedBeforeThePromptEndsTheRun(t *testing.T) {
	const runID = "20261222T100500Z-nightly"
	rig := newHCRig(t, runID)
	finished := runnerTerm("t5", "finished", 0, "", map[string]string{"bermuda.run": runID})
	rig.fake.OnRPC("terminal.list", herdrtest.Result(runnerList())).Contains("bermuda.agent")
	rig.fake.OnRPC("terminal.get", herdrtest.Result(finished))
	rig.fake.OnCLI("send", herdrtest.CLIError("finished", "t5 has finished"))
	job := hcJob()
	job.Kind = "codex"
	job.Timeout = 6 * time.Second

	start := time.Now()
	run, _ := rig.runner.Execute(context.Background(), job, runID)
	if took := time.Since(start); took >= job.Timeout {
		t.Errorf("the run waited out its whole %s budget (%s) on a terminal that had already finished", job.Timeout, took.Round(100*time.Millisecond))
	}
	if run.ParkReason == ParkAgentLost {
		t.Errorf("filed as %q: hc said plainly that the program had ended, nothing was lost sight of", run.ParkReason)
	}
}
