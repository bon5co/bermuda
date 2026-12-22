package main

import (
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

// "bermuda flow close" on the TUI (R15) closes the space the run left open and no
// other. The herdr TUI hands workspace ids out again after a restart
// (internal/runner/workspace.go: "the id exists under some other name, which means
// herdr reused it after a restart and it belongs to somebody else now, so it is left
// alone"), so the id on an old row can by now name a person's own workspace.
func TestRV11FlowCloseLeavesAWorkspaceThatIsNoLongerTheRunsAlone(t *testing.T) {
	s := flowStore(t)
	hrdIsolate(t)
	fake := herdrtest.NewHerdr(t).Use("HERDR_BIN_PATH")
	const ws = `{"workspace_id":"w7","label":"client website"}`
	fake.OnCLI("workspace get w7", herdrtest.Out(`{"id":"1","result":{"workspace":`+ws+`}}`))
	fake.OnCLI("workspace list", herdrtest.Out(`{"id":"1","result":{"workspaces":[`+ws+`]}}`))
	fake.OnCLI("workspace close", herdrtest.Out(`{"id":"1","result":{}}`))
	fbParkedRow(t, s, "w7", "parked") // its space was called FLOWS:heals:abc123

	out, err := captureStdout(t, func() error { return flowClose([]string{"r1"}) })
	if c := fake.CLI("workspace close"); len(c) != 0 {
		t.Errorf("herdr %s: w7 is called \"client website\" now, it is not the space of run r1 (printed %q, err %v)", c[0].Line(), out, err)
	}
}
