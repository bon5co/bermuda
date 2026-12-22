package herdr

import (
	"context"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// RV6: hc send says whether the agent went to work: "started: Whether it went
// working within a few seconds" (hc schema, SendResult). started:false (measured
// with an agent that reports idle and drops its input) is the swallowed first
// prompt the runner's resend exists for. The TUI answers it with
// agent_prompt_stalled ("--wait requires an observed working or blocked state
// within 5000ms; otherwise it returns agent_prompt_stalled", herdr agent prompt
// --help). The hc backend drops the answer and waits for a turn that never starts:
// to the job's timeout, or for ever without one.
func TestRV6PromptTheAgentNeverStartedOnIsStalled(t *testing.T) {
	runTestFast(t)
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(runTerm("t7", "live", 0, "idle", nil)))
	fake.OnCLI("send", herdrtest.Out(`{"started":false,"status":"idle","turn":0}`))
	fake.OnCLI("wait", herdrtest.Out(`{"ended":true,"status":"idle","turn":0}`))

	status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 3*time.Second)
	if !herdrcli.Code(err, CodePromptStalled) {
		t.Errorf("AgentPrompt = %q, %v; want code %s, the one the runner sends again on", status, err, CodePromptStalled)
	}
}
