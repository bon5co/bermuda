package runner

import (
	"context"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
)

// An agent can stop at a dialog before it has reported any status. Measured on hc
// 0.1.23 with claude 2.1.354, three runs of three: "claude --add-dir <run dir>" in a
// state directory claude does not trust asks "Is this a directory you created or one
// you trust?" with status null. hc has nothing to refuse the prompt on, types it into
// the dialog and answers {"started":null,"status":null,"turn":0}; no turn ever comes.
//
// Runner.StartTimeout "bounds waiting for the agent to become interactive". On the TUI
// "herdr agent start" enforces it: it fails at once on a dialog and otherwise within the
// timeout. On hc nothing does, so the run holds its slot for the whole job timeout, and
// a job without one (Job.Timeout: "Zero means wait indefinitely") never ends.
func TestRV20AgentThatNeverReportsAStatusDoesNotHoldTheRunForEver(t *testing.T) {
	const runID = "20261222T130000Z-nightly"
	labels := map[string]string{"bermuda.run": runID}
	for name, reports := range map[string]bool{
		"at a dialog, no status":       false,
		"control: reports a second in": true,
	} {
		t.Run(name, func(t *testing.T) {
			rig := newHCRig(t, runID)
			rig.runner.StartTimeout, rig.runner.ResultGrace = 3*time.Second, time.Second
			rig.faAgentIs(runnerTerm("t5", "live", 0, "", labels))()
			rig.fake.OnCLI("send", herdrtest.Out(`{"started":null,"status":null,"turn":0}`))
			rig.fake.OnCLI("wait", herdrtest.Out("{}"))
			want := OutcomeParked
			if reports {
				want = OutcomeDone
				rig.writeResult("ok")
				ready := rig.faAgentIs(runnerTerm("t5", "live", 0, "idle", labels))
				ended := rig.faAgentIs(runnerTerm("t5", "live", 1, "done", labels))
				time.AfterFunc(time.Second, ready)
				defer rig.faAfterFirstSend(faStep{1500 * time.Millisecond, ended})()
			}
			job := hcJob()
			job.Timeout = 0

			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			run, _ := rig.runner.Execute(ctx, job, runID)
			if ctx.Err() != nil {
				t.Errorf("the run was still waiting after 15s, with a start timeout of 3s, for an agent that has not said a word since it was launched")
			} else if run.Outcome != want {
				t.Errorf("outcome %q/%q, want %q", run.Outcome, run.ParkReason, want)
			}
		})
	}
}
