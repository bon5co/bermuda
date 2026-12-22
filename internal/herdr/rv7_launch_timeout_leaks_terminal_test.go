package herdr

import (
	"context"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
)

// RV7: Launch promises "A *Launched comes back if and only if a tab (or terminal)
// was created, even when the start then failed, so the caller can close it"
// (Backend.Launch). An hc run that is cut at the call deadline has usually started
// its program already (the core does the work; the CLI only waits for the reply).
// The caller is told no terminal exists, so an unprompted agent is left running
// that no run row names and nothing ever closes. An unreadable reply is already
// handled by looking the name up; a timeout is not.
func TestRV7LaunchCutAtItsDeadlineStillAccountsForTheTerminal(t *testing.T) {
	h, fake := fastHC(t)
	h.CallTimeout = time.Second
	spec := runSpec()
	started := runTerm("t17", "live", 0, "idle", map[string]string{LabelRun: spec.RunID, LabelAgent: spec.AgentName})
	fake.OnRPC("terminal.list", herdrtest.Result(runList(started)))
	fake.OnRPC("terminal.list", herdrtest.Result(runList())).Contains(LabelAnchor)
	fake.OnRPC("terminal.get", herdrtest.Result(started))
	fake.OnCLI("run", herdrtest.Out(runStarted).After(3*time.Second)) // the terminal is up, the reply is late
	fake.OnCLI("kill", herdrtest.Out("{}"))
	fake.OnCLI("rm", herdrtest.Out("{}"))

	got, err := h.Launch(context.Background(), spec)
	if err == nil && got == nil {
		t.Fatal("Launch returned neither a terminal nor an error")
	}
	if got == nil && len(fake.CLI("kill t17")) == 0 {
		t.Errorf("Launch = nil, %v: terminal t17 carries this run's labels and is live, but the caller was not given it and it was not closed", err)
	}
}
