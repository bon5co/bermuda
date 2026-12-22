package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdrcli"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// RV9 (TUI, S1.6): "bermuda ensure" runs after a Herdr restart or live handoff,
// while runs are in flight. On origin/main the in-flight row had no agent name, so
// a herdr that could not answer yet left it running. The row now names its agent
// from launch (R10), and resolveRun reads ANY AgentGet error as "agent gone": a
// run that is alive and supervised is parked as orphaned because the socket was
// not up. This test passes on origin/main and fails on the reviewed head.
func TestRV9TUIRunInFlightSurvivesAnEnsureWhileHerdrCannotAnswer(t *testing.T) {
	dir := t.TempDir()
	for _, k := range []string{"BERMUDA_HERDR", "HC_TERMINAL_ID", "HERDR_PANE_ID", "HERDR_TAB_ID", "HERDR_WORKSPACE_ID"} {
		t.Setenv(k, "")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BERMUDA_STATE_DIR", filepath.Join(dir, "state"))
	script := `#!/bin/sh
echo "$1 $2" >> '` + dir + `/calls'
case "$1 $2" in
"workspace create"|"workspace get") echo '{"id":"1","result":{"workspace":{"workspace_id":"w1","label":"Bermuda"},"root_pane":{"pane_id":"p0","tab_id":"t0","workspace_id":"w1"}}}' ;;
"workspace list") echo '{"id":"1","result":{"workspaces":[]}}' ;;
"tab create") echo '{"id":"1","result":{"root_pane":{"pane_id":"p9","tab_id":"t9","workspace_id":"w1"}}}' ;;
"pane process-info") echo '{"id":"1","result":{"process_info":{"pane_id":"p9","shell_pid":42,"foreground_process_group_id":42}}}' ;;
"agent start") echo '{"id":"1","result":{"agent":{"name":"x","pane_id":"p9"}}}' ;;
"agent prompt") exec sleep 60 ;;
"agent get") echo 'connect: connection refused (is the herdr server running?)' >&2; exit 1 ;;
*) echo '{"id":"1","result":{}}' ;;
esac
`
	bin := filepath.Join(dir, "herdr")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HERDR_BIN_PATH", bin)

	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	job := store.Job{ID: "nightly", Name: "nightly", Prompt: "do it", CWD: t.TempDir(), Kind: "claude"}
	if err := s.PutJob(context.Background(), job); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _, _ = executePrompt(ctx, s, job, "manual") }()
	defer func() { cancel(); <-done }()

	deadline := time.Now().Add(20 * time.Second)
	for {
		b, _ := os.ReadFile(filepath.Join(dir, "calls"))
		if strings.Contains(string(b), "agent prompt") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the agent was never prompted; herdr was asked:\n%s", b)
		}
		time.Sleep(20 * time.Millisecond)
	}

	if _, err := reconcileRuns(context.Background(), s, herdrcli.New()); err != nil {
		t.Fatal(err)
	}
	runs, err := s.JobRuns(context.Background(), "nightly", 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	if runs[0].Outcome != "running" {
		t.Errorf("row is %q/%q while its supervisor is waiting on the agent; want running: herdr not answering is not the agent being gone", runs[0].Outcome, runs[0].ParkReason)
	}
}
