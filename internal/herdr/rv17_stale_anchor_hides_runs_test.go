package herdr

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
)

// R12: herdr-app "nests children only under a terminal whose program reports a
// status". A board ended with kill -9 leaves its labels on the shell it ran in, and
// hc takes the status away (measured on 0.1.23), so that terminal is no longer
// anything a run can be shown under. The board that is open now is.
func TestRV17RunsAreParentedToTheOpenBoardNotToAKilledOne(t *testing.T) {
	h, fake := fastHC(t)
	term := func(addr string, status any) string {
		b, _ := json.Marshal(map[string]any{"address": addr, "state": "live", "turn": 0, "cwd": "/w", "status": status,
			"labels": map[string]string{"bermuda.anchor": "1", "bermuda.board": "1"}})
		return string(b)
	}
	fake.OnRPC("terminal.list", herdrtest.Result(runList(
		term("t10", nil), // the shell a killed board left behind
		term("t20", map[string]string{"app": "bermuda", "state": "idle"}))))
	fake.OnCLI("run", herdrtest.Out(runStarted))
	if _, err := h.Launch(context.Background(), runSpec()); err != nil {
		t.Fatal(err)
	}
	if line := fake.CLI("run")[0].Line(); !strings.Contains(line, " --parent t20 ") {
		t.Errorf("the run is not under the open board t20, so the sidebar shows it nowhere:\n%s", line)
	}
}
