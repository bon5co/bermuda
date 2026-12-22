package runner

import (
	"context"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

// The same misreading one level down: a flow step whose space could not be looked up
// once is launched in bermuda's own space. Its terminal then carries the wrong
// bermuda.space label (S3.2a), so closing the flow's space does not end it.
func TestRV16StepGoesIntoItsFlowsSpaceAfterOneFailedLook(t *testing.T) {
	const runID, space = "20261222T120000Z-heals-verify", "hc:vs-flows-heals-abc123"
	doc := herdrtest.Result(`{"value":{"spaces":{"` + space + `":{"label":"FLOWS:heals:abc123","cwd":"/work","created":"2026-12-22T00:00:00Z"}}},"version":2}`)
	rig := newHCRig(t, runID)
	rig.fake.OnRPC("doc.get", herdrtest.RPCError("unavailable", "core is restarting"), doc)
	rig.writeResult("ok")
	job := hcJob()
	job.WorkspaceID = space

	if _, err := rig.runner.Execute(context.Background(), job, runID); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	for _, c := range rig.fake.CLI("run") {
		if !strings.Contains(c.Line(), "--label bermuda.space="+space+" ") {
			t.Errorf("the step was launched outside its flow's space %s, which is still there:\n%s", space, c.Line())
		}
	}
}
