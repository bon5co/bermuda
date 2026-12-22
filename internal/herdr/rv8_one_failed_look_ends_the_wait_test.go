package herdr

import (
	"context"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// RV8: S3.5: after the send, "wait until turn > T and status in {idle, done,
// blocked}; return that status"; the only other end is the deadline. The wait is
// a loop of short hc calls over what can be hours, and it gives up on the first
// terminal.get that fails for any reason, a core restart included ("programs keep
// running", hc schema server.restart). The runner then counts the agent as lost:
// a job with no timeout that has run over 15 minutes is parked agent_lost on the
// spot while its agent works on.
func TestRV8OneFailedLookDoesNotEndTheWait(t *testing.T) {
	for name, failure := range map[string]herdrtest.Reply{
		"core restarting": herdrtest.RPCError("unavailable", "core is restarting"),
		"slow answer":     herdrtest.Result(runTerm("t7", "live", 0, "working", nil)).After(1500 * time.Millisecond),
	} {
		t.Run(name, func(t *testing.T) {
			runTestFast(t)
			h, fake := fastHC(t)
			h.CallTimeout = time.Second
			fake.OnRPC("terminal.get", herdrtest.Replies(
				herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)),    // turn T
				herdrtest.Result(runTerm("t7", "live", 0, "working", nil)), // at work
				failure, // one look that fails
				herdrtest.Result(runTerm("t7", "live", 1, "idle", nil)), // finished
			)...)
			fake.OnCLI("send", herdrtest.Out(`{"started":true,"status":"idle","turn":0}`))
			fake.OnCLI("wait", herdrtest.Out("{}"))

			status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 20*time.Second)
			if err != nil || status != herdrcli.StatusIdle {
				t.Errorf("AgentPrompt = %q, %v; want idle: the agent finished its turn, one look at it failed", status, err)
			}
		})
	}
}
