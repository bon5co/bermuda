package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/alog"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// boardJSONScan is how many of the newest parked runs were once looked at to find the
// ones that need somebody. Nothing does that any more; the tests park more than that.
const boardJSONScan = 200

// The list is bounded and the count is not: a person is told of all of them.
func TestV4BoardJSONCountsWhatItDoesNotList(t *testing.T) {
	boardJSONEnv(t)
	s := boardJSONStore(t)
	now := time.Now()
	n := boardJSONNeeds + 30
	for i := range n {
		id := fmt.Sprintf("job-%03d", i)
		boardPutJob(t, s, store.Job{ID: id, Prompt: "p"})
		boardPutRun(t, s, store.Run{ID: id + "-1", JobID: id, Outcome: "parked", ParkReason: "blocked", StartedAt: now.Add(-time.Duration(1000+i) * time.Minute)})
	}
	for i := range boardJSONRuns {
		boardPutRun(t, s, store.Run{ID: fmt.Sprintf("busy-%03d", i), JobID: "busy", Outcome: "done", StartedAt: now.Add(-time.Duration(i) * time.Minute)})
	}
	snap := snapshotNow(t)
	if snap.NeedsYou != n || len(snap.Runs) != boardJSONRuns+boardJSONNeeds || snap.Totals.Runs != n+boardJSONRuns {
		t.Errorf("needs_you %d, %d runs listed of %d; want %d, %d of %d", snap.NeedsYou, len(snap.Runs), snap.Totals.Runs,
			n, boardJSONRuns+boardJSONNeeds, n+boardJSONRuns)
	}
}

// Answering a blocked agent ends its run, whatever the store still says, and there is
// nothing left to do about what the job parked on before.
func TestV4BoardJSONAnAnsweredRunSettlesTheOnesBeforeIt(t *testing.T) {
	boardJSONEnv(t)
	s := boardJSONStore(t)
	boardPutJob(t, s, store.Job{ID: "nightly", Prompt: "p"})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "result.json"), []byte(`{"status":"ok","note":"done"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	boardPutRun(t, s, store.Run{ID: "n1", JobID: "nightly", Outcome: "parked", ParkReason: "timeout", StartedAt: now.Add(-2 * time.Hour)})
	boardPutRun(t, s, store.Run{ID: "n2", JobID: "nightly", Outcome: "parked", ParkReason: "blocked", RunDir: dir, StartedAt: now.Add(-time.Hour)})
	if snap := snapshotNow(t); snap.NeedsYou != 0 {
		t.Errorf("needs_you = %d after the agent wrote its result", snap.NeedsYou)
	}
}

// A copy of a state directory where nothing can be written, a mounted backup for one:
// everything in it is there, and the scheduler does not run in it.
func TestV4BoardJSONOnAReadOnlyPath(t *testing.T) {
	dir := boardJSONEnv(t)
	s := boardJSONStore(t)
	boardPutJob(t, s, store.Job{ID: "nightly", Prompt: "p"})
	s.Close()
	if _, err := alog.Write(alog.Dir(dir), alog.Entry{Repo: "acme/widget", Branch: "main", Topic: "release", Body: "Cut release-42."}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockPath(roleDaemon), []byte("4242"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(alog.Dir(dir), ".lock")); err != nil {
		t.Fatal(err)
	}
	var paths []string
	if err := filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
		paths = append(paths, path)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	chmod := func(d, f os.FileMode) {
		for _, path := range paths {
			mode := f
			if st, err := os.Stat(path); err == nil && st.IsDir() {
				mode = d
			}
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	chmod(0o500, 0o400)
	t.Cleanup(func() { chmod(0o700, 0o600) })
	if f, err := os.Create(filepath.Join(dir, "probe")); err == nil {
		f.Close()
		t.Skip("this user can write anywhere")
	}
	snap := snapshotNow(t)
	if len(snap.Jobs) != 1 || len(snap.ALog) != 1 || len(snap.Errors) != 0 || snap.Scheduler.Running {
		t.Errorf("%d jobs, %d entries, errors %q, scheduler %+v; want 1, 1, none, not running",
			len(snap.Jobs), len(snap.ALog), snap.Errors, snap.Scheduler)
	}
}

// A run's steps are bounded as well, and say so.
func TestV4BoardJSONSaysHowManyStepsThereAre(t *testing.T) {
	boardJSONEnv(t)
	s := boardJSONStore(t)
	for run, n := range map[string]int{"long-1": boardJSONSteps + 5, "short-1": 2} {
		boardPutRun(t, s, store.Run{ID: run, Flow: "f", Outcome: "running", StartedAt: time.Now()})
		steps := make([]store.Step, n)
		for i := range steps {
			steps[i] = store.Step{ID: fmt.Sprintf("s%d", i), Run: "true"}
		}
		if err := s.SeedRunSteps(context.Background(), run, steps); err != nil {
			t.Fatal(err)
		}
	}
	snap := snapshotNow(t)
	if r := runIn(snap, "long-1"); len(r.Steps) != boardJSONSteps || r.StepsTotal != boardJSONSteps+5 {
		t.Errorf("%d steps of %d", len(r.Steps), r.StepsTotal)
	}
	if r := runIn(snap, "short-1"); len(r.Steps) != 2 || r.StepsTotal != 0 {
		t.Errorf("%d steps, steps_total %d; want 2 and nothing to say", len(r.Steps), r.StepsTotal)
	}
}

func v4Exec(t *testing.T, dir, stmt string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "bermuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(stmt); err != nil {
		t.Fatal(err)
	}
}

// An older store is shown, with one line on what to do about it.
func TestV4BoardJSONSaysThatAStoreIsOlder(t *testing.T) {
	dir := boardJSONEnv(t)
	s := boardJSONStore(t)
	boardPutJob(t, s, store.Job{ID: "nightly", Prompt: "p"})
	s.Close()
	if snap := snapshotNow(t); len(snap.Errors) != 0 {
		t.Errorf("a store of this version has errors %q", snap.Errors)
	}
	v4Exec(t, dir, "ALTER TABLE runs DROP COLUMN check_list")
	snap := snapshotNow(t)
	if len(snap.Jobs) != 1 || len(snap.Errors) != 1 || !strings.Contains(snap.Errors[0], "`bermuda ensure`") {
		t.Errorf("%d jobs, errors %q; want the job and one line naming bermuda ensure", len(snap.Jobs), snap.Errors)
	}
}
