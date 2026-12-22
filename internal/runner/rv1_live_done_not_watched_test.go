package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

// RV1: on hc a LIVE agent reports "done" at the end of every turn nobody was
// watching (herdr-app AGENTS.md: "done = finished while the user wasn't looking
// (it becomes idle once they look)"; measured on hc 0.1.23 with claude 2.1.354:
// {"state":"live","turn":1,"status":{"state":"done"}}). S3.6 gives StatusDone to
// a FINISHED terminal "so watchIdle ends"; a live one can still write its
// result.json, exactly like an idle one, and the runner has to keep watching it.
func TestRV1LiveAgentThatEndsItsTurnIsWatchedForItsResult(t *testing.T) {
	for _, state := range []string{"idle", "done"} { // idle is the control: it passes today
		t.Run(state, func(t *testing.T) {
			const runID = "20261222T100000Z-nightly"
			rig := newHCRig(t, runID)
			labels := map[string]string{"bermuda.run": runID}
			live := func(turn int) string { return runnerTerm("t5", "live", turn, state, labels) }
			rig.fake.OnRPC("terminal.list", herdrtest.Replies(
				herdrtest.Result(runnerList(runnerTerm("t5", "live", 0, "idle", labels))),
				herdrtest.Result(runnerList(live(1))))...).Contains("bermuda.agent")
			rig.fake.OnRPC("terminal.get", herdrtest.Result(live(1)))

			// The agent writes its result a second after its first turn ended.
			wrote := make(chan struct{})
			go func() {
				defer close(wrote)
				for i := 0; i < 1000 && len(rig.fake.CLI("send")) == 0; i++ {
					time.Sleep(10 * time.Millisecond)
				}
				time.Sleep(time.Second)
				b, _ := json.Marshal(Result{Status: "ok", Note: "from the agent"})
				tmp := filepath.Join(rig.runDir, "result.tmp")
				_ = os.WriteFile(tmp, b, 0o644)
				_ = os.Rename(tmp, filepath.Join(rig.runDir, "result.json"))
			}()

			job := hcJob()
			job.Timeout = 8 * time.Second
			run, err := rig.runner.Execute(context.Background(), job, runID)
			<-wrote
			if err != nil {
				t.Fatalf("Execute: %v", err)
			}
			if run.Outcome != OutcomeDone {
				t.Errorf("outcome %q/%q after %s: a live agent reporting %q was given up on with %s of its budget left; want done from the result.json it wrote",
					run.Outcome, run.ParkReason, run.EndedAt.Sub(run.StartedAt).Round(10*time.Millisecond), state, job.Timeout)
			}
		})
	}
}
