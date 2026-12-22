package herdr

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/statefs"
)

// R38: a run is shown under the board that lists it, the one of the store it is
// recorded in, and under no other.
func TestV4LaunchParentsTheRunToItsOwnStoresBoard(t *testing.T) {
	mine, other := t.TempDir(), t.TempDir()
	board := func(addr, stateDir string) string {
		labels := map[string]string{"bermuda.anchor": "1", "bermuda.board": "1"}
		if stateDir != "" {
			labels[V4LabelStore] = statefs.V4StoreID(stateDir)
		}
		b, _ := json.Marshal(map[string]any{"address": addr, "state": "live", "cwd": "/w", "labels": labels,
			"status": map[string]string{"app": "bermuda", "state": "idle"}})
		return string(b)
	}
	t.Setenv("HOME", t.TempDir())
	for name, tc := range map[string]struct {
		stateDir string
		boards   []string
		want     string
	}{
		"its own, not the first":           {mine, []string{board("t3", other), board("t4", ""), board("t5", mine)}, "t5"},
		"only others are open":             {mine, []string{board("t3", other), board("t4", "")}, ""},
		"default store, unlabelled board":  {"", []string{board("t3", other), board("t4", "")}, "t4"},
		"default store by its path":        {statefs.V4DefaultDir(), []string{board("t4", "")}, "t4"},
		"default store, labelled board":    {"", []string{board("t4", statefs.V4DefaultDir())}, "t4"},
		"default store, only another open": {"", []string{board("t3", other)}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.list", herdrtest.Result(runList(tc.boards...)))
			fake.OnCLI("run", herdrtest.Out(runStarted))
			spec := runSpec()
			spec.V4StateDir = tc.stateDir
			if _, err := h.Launch(context.Background(), spec); err != nil {
				t.Fatal(err)
			}
			line := fake.CLI("run")[0].Line()
			if tc.want == "" && strings.Contains(line, "--parent") {
				t.Errorf("under a board that does not list it: %s", line)
			}
			if tc.want != "" && !strings.Contains(line, " --parent "+tc.want+" ") {
				t.Errorf("want --parent %s: %s", tc.want, line)
			}
		})
	}
}
