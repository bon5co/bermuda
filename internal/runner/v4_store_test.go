package runner

import (
	"context"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/statefs"
)

// R38: the runner says which store a run is recorded in, so the run goes under the
// board that shows that store and not under whichever is open.
func TestV4RunGoesUnderTheBoardOfItsOwnStore(t *testing.T) {
	const runID = "20261222T100000Z-nightly"
	rig := newHCRig(t, runID)
	rig.writeResult("ok")
	board := func(addr, stateDir string) string {
		return strings.Replace(runnerTerm(addr, "live", 0, "idle", map[string]string{
			"bermuda.anchor": "1", "bermuda.board": "1", "bermuda.store": statefs.V4StoreID(stateDir)}), `"claude-code"`, `"bermuda"`, 1)
	}
	rig.fake.OnRPC("terminal.list", herdrtest.Result(runnerList(
		board("t3", t.TempDir()), board("t4", rig.runner.StateDir)))).Contains("bermuda.anchor")
	if _, err := rig.runner.Execute(context.Background(), hcJob(), runID); err != nil {
		t.Fatal(err)
	}
	if line := rig.fake.CLI("run")[0].Line(); !strings.Contains(line, " --parent t4 ") {
		t.Errorf("want --parent t4, the board of the run's store: %s", line)
	}
}
