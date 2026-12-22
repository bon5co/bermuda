package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/store"
)

// docs/board.md: "It is a read." A process that holds the store's write lock for
// longer than busy_timeout must not fail it: WAL readers do not wait for writers.
func TestRV4BoardJSONReadsWhileAnotherProcessWrites(t *testing.T) {
	dir := boardJSONEnv(t)
	s := boardJSONStore(t)
	boardPutJob(t, s, store.Job{ID: "nightly", Prompt: "p"})
	s.Close()

	db, err := sql.Open("sqlite", filepath.Join(dir, "bermuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer db.Exec("ROLLBACK")

	start := time.Now()
	snap, err := takeBoardSnapshot(context.Background(), time.Now())
	if err != nil {
		t.Fatalf("the snapshot failed after %s: %v", time.Since(start).Round(100*time.Millisecond), err)
	}
	if len(snap.Jobs) != 1 {
		t.Errorf("%d jobs, want 1", len(snap.Jobs))
	}
}

// docs/board.md: needs_you is "how many runs and checklist items wait on a person,
// before any bound", and runs holds "50 that need somebody, however old". A job
// that parks every few minutes must not push another job's parked run out of both.
func TestRV4BoardJSONKeepsAnOldParkedRunBehindANoisyJob(t *testing.T) {
	boardJSONEnv(t)
	s := boardJSONStore(t)
	now := time.Now()
	boardPutJob(t, s, store.Job{ID: "release", Prompt: "p"})
	boardPutJob(t, s, store.Job{ID: "poller", Prompt: "p"})
	boardPutRun(t, s, store.Run{ID: "release-1", JobID: "release", Outcome: "parked",
		ParkReason: "blocked", StartedAt: now.Add(-24 * time.Hour)})
	for i := range boardJSONScan {
		boardPutRun(t, s, store.Run{ID: fmt.Sprintf("poller-%03d", i), JobID: "poller", Outcome: "parked",
			ParkReason: "timeout", StartedAt: now.Add(-time.Duration(i) * time.Minute)})
	}
	snap := snapshotNow(t)
	if runIn(snap, "release-1") == nil {
		t.Error("the run of release that is blocked on a person is not in the snapshot")
	}
	if snap.NeedsYou != 2 {
		t.Errorf("needs_you = %d, want 2 (release and poller)", snap.NeedsYou)
	}
}

// A flow's "last run" must be its last run or nothing, never an older one that is
// listed only because it needs somebody.
func TestRV4BoardJSONFlowLastIsNotAnOlderRun(t *testing.T) {
	boardJSONEnv(t)
	s := boardJSONStore(t)
	now := time.Now()
	writeFlowRV4(t, "triage")
	if _, err := s.NewThread(context.Background(), "triage-1", ""); err != nil {
		t.Fatal(err)
	}
	boardPutRun(t, s, store.Run{ID: "triage-1", JobID: "triage", Flow: "triage", Input: "report 1", Thread: "triage-1",
		Outcome: "parked", ParkReason: "no_result", StartedAt: now.Add(-48 * time.Hour)})
	boardPutRun(t, s, store.Run{ID: "triage-2", JobID: "triage", Flow: "triage", Input: "report 2",
		Outcome: "done", StartedAt: now.Add(-24 * time.Hour)})
	for i := range boardJSONRuns {
		boardPutRun(t, s, store.Run{ID: fmt.Sprintf("busy-%03d", i), JobID: "busy", Outcome: "done",
			StartedAt: now.Add(-time.Duration(i) * time.Minute)})
	}
	snap := snapshotNow(t)
	if len(snap.Flows) != 1 {
		t.Fatalf("flows = %+v", snap.Flows)
	}
	if last := snap.Flows[0].Last; last != nil && last.Run != "triage-2" {
		t.Errorf("flow triage says its last run is %s (%s); it is triage-2 (done)", last.Run, last.Outcome)
	}
}

func writeFlowRV4(t *testing.T, id string) {
	t.Helper()
	if err := os.MkdirAll(flowDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	body := "about: triage a report\ninput: a report\nsteps:\n  - id: assess\n    agent: look at {{input}}\n"
	if err := os.WriteFile(filepath.Join(flowDir(), id+".yml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
