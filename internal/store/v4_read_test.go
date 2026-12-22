package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

func v4Seed(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func v4Read(t *testing.T, dir string) *Store {
	t.Helper()
	r, err := V4OpenRead(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func v4Put(t *testing.T, s *Store, runs ...Run) {
	t.Helper()
	for _, r := range runs {
		if err := s.PutRun(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
}

func v4Files(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// The path has what a URI gives a meaning to, and is still that path.
func TestV4OpenReadSeesTheWALAndCannotWrite(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a b#c%20d")
	s := v4Seed(t, dir)
	v4Put(t, s, Run{ID: "r1", JobID: "nightly", Outcome: "done", StartedAt: time.Now()})
	if st, err := os.Stat(filepath.Join(dir, "bermuda.db-wal")); err != nil || st.Size() == 0 {
		t.Fatalf("the run is not in the -wal, so this proves nothing: %v", err)
	}
	r := v4Read(t, dir)
	if n, err := r.V4RunCount(context.Background()); err != nil || n != 1 {
		t.Errorf("%d runs (%v), want the one that is still in the -wal", n, err)
	}
	if r.V4Old {
		t.Error("a store of this version read as an older one")
	}
	if err := r.PutRun(context.Background(), Run{ID: "r2", Outcome: "done", StartedAt: time.Now()}); err == nil {
		t.Error("a store opened to read took a write")
	}
}

// v4OldStore is what a bermuda from before flows, threads and most columns left.
func v4OldStore(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "bermuda.db")+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, stmt := range []string{
		`CREATE TABLE jobs (id TEXT PRIMARY KEY, prompt TEXT NOT NULL, cwd TEXT NOT NULL DEFAULT '',
			kind TEXT NOT NULL DEFAULT 'claude', created_at INTEGER NOT NULL, name TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE runs (id TEXT PRIMARY KEY, job_id TEXT NOT NULL, outcome TEXT NOT NULL, park_reason TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '', run_dir TEXT NOT NULL DEFAULT '', tab_id TEXT NOT NULL DEFAULT '',
			agent_name TEXT NOT NULL DEFAULT '', started_at INTEGER NOT NULL, ended_at INTEGER)`,
		`INSERT INTO jobs (id, prompt, created_at, name) VALUES ('nightly', 'p', 1700000000, 'Nightly')`,
		`INSERT INTO runs (id, job_id, outcome, park_reason, started_at) VALUES ('r1', 'nightly', 'parked', 'timeout', 1700000100)`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
}

func v4Schema(t *testing.T, dir string) (out string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, "bermuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.QueryRow("SELECT group_concat(name || ':' || coalesce(sql, ''), char(10)) FROM sqlite_master").Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestV4OpenReadReadsAnOlderStoreAsItIs(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	v4OldStore(t, dir)
	before := v4Schema(t, dir)

	r := v4Read(t, dir)
	if !r.V4Old {
		t.Error("nothing says that the store is an older one")
	}
	jobs, err := r.Jobs(ctx)
	if err != nil || len(jobs) != 1 || jobs[0].Name != "Nightly" || jobs[0].Schedule != ScheduleManual || !jobs[0].Enabled {
		t.Errorf("jobs %+v (%v), want Nightly with what an upgrade would fill in", jobs, err)
	}
	stuck, err := r.V4Unsettled(ctx)
	if err != nil || len(stuck) != 1 || stuck[0].ID != "r1" || stuck[0].Trigger != "manual" {
		t.Errorf("unsettled %+v (%v), want r1", stuck, err)
	}
	if threads, err := r.Threads(ctx); err != nil || len(threads) != 0 {
		t.Errorf("threads %+v (%v), want none and no error", threads, err)
	}
	if steps, err := r.RunStepsFor(ctx, []string{"r1"}); err != nil || len(steps) != 0 {
		t.Errorf("steps %+v (%v)", steps, err)
	}
	r.Close()
	if after := v4Schema(t, dir); after != before {
		t.Errorf("reading changed the store from\n%s\nto\n%s", before, after)
	}
}

// Every table a reader uses is one the views are made for, so a column added to the
// schema later cannot break the reading of a store that does not have it yet.
func TestV4CurrentColumnsKnowEveryTableRead(t *testing.T) {
	columns, err := v4CurrentColumns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range v4ReadTables {
		if len(columns[table]) == 0 {
			t.Errorf("no columns for %s", table)
		}
	}
	for _, want := range strings.Split(strings.Join(strings.Fields(runColumns), ""), ",") {
		found := false
		for _, c := range columns["runs"] {
			found = found || c.name == want
		}
		if !found {
			t.Errorf("runs.%s is read and not known", want)
		}
	}
}

func v4ReadOnly(t *testing.T, dir string) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, f := range files {
		if err := os.Chmod(f, 0o400); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) // #nosec G302 -- a directory, owner-only
	if f, err := os.Create(filepath.Join(dir, "probe")); err == nil {
		f.Close()
		t.Skip("this user can write anywhere")
	}
}

// Closed for good: everything is in the one file.
func TestV4OpenReadOnAReadOnlyPath(t *testing.T) {
	dir := t.TempDir()
	s := v4Seed(t, dir)
	v4Put(t, s, Run{ID: "r1", JobID: "nightly", Outcome: "done", StartedAt: time.Now()})
	s.Close()
	v4ReadOnly(t, dir)
	before := v4Files(t, dir)
	if n, err := v4Read(t, dir).V4RunCount(context.Background()); err != nil || n != 1 {
		t.Errorf("%d runs (%v), want 1", n, err)
	}
	if after := v4Files(t, dir); after != before {
		t.Errorf("files were %s, are %s", before, after)
	}
}

// A copy of a store in use, -wal and -shm included, reads the same; one whose -shm did
// not come along is refused, because what is only in its -wal would be missing without
// a word.
func TestV4OpenReadOnAReadOnlyCopyOfAStoreInUse(t *testing.T) {
	live := t.TempDir()
	s := v4Seed(t, live)
	v4Put(t, s, Run{ID: "r1", JobID: "nightly", Outcome: "done", StartedAt: time.Now()})
	for name, files := range map[string][]string{
		"whole":       {"bermuda.db", "bermuda.db-wal", "bermuda.db-shm"},
		"without shm": {"bermuda.db", "bermuda.db-wal"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			for _, f := range files {
				raw, err := os.ReadFile(filepath.Join(live, f))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, f), raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			v4ReadOnly(t, dir)
			r, err := V4OpenRead(context.Background(), dir)
			if name != "whole" {
				if err == nil || !strings.Contains(err.Error(), "bermuda.db-wal holds changes") {
					t.Errorf("err = %v, want one that says what is missing", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			if n, err := r.V4RunCount(context.Background()); err != nil || n != 1 {
				t.Errorf("%d runs (%v), want the one in the -wal", n, err)
			}
		})
	}
}

// How many runs parked since says nothing about whether somebody is needed.
func TestV4UnsettledIsNotBoundedByWhatParkedSince(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	s := v4Seed(t, dir)
	now := time.Now()
	at := func(min int) time.Time { return now.Add(-time.Duration(min) * time.Minute) }
	if err := s.PutJob(ctx, Job{ID: "poller", Prompt: "p"}); err != nil {
		t.Fatal(err)
	}
	for i := range 300 {
		v4Put(t, s, Run{ID: fmt.Sprintf("poller-%03d", i), JobID: "poller", Outcome: "parked", ParkReason: "timeout", StartedAt: at(i)},
			Run{ID: fmt.Sprintf("flow-%03d", i), JobID: "triage", Flow: "triage", Input: fmt.Sprintf("report %d", i), Outcome: "parked", ParkReason: "step_failed", StartedAt: at(1000 + i)})
	}
	v4Put(t, s, Run{ID: "flow-again", JobID: "triage", Flow: "triage", Input: "report 7", Outcome: "done", StartedAt: at(1)})
	stuck, err := s.V4Unsettled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(stuck) != 300 || stuck[0].ID != "poller-000" || stuck[0].Earlier != 299 || stuck[299].ID != "flow-299" || stuck[299].Earlier != 0 {
		t.Errorf("%d pieces of work, first %s (%d earlier), last %s; want 300: poller-000 (299) and 299 reports",
			len(stuck), stuck[0].ID, stuck[0].Earlier, stuck[len(stuck)-1].ID)
	}
	for _, w := range stuck {
		if w.Input == "report 7" {
			t.Error("report 7 has finished since")
		}
	}
}

func TestV4LastFlowRuns(t *testing.T) {
	s := v4Seed(t, t.TempDir())
	now := time.Now()
	v4Put(t, s,
		Run{ID: "a1", Flow: "a", Outcome: "parked", StartedAt: now.Add(-time.Hour)},
		Run{ID: "a2", JobID: "nightly", Flow: "a", Input: "x", Outcome: "done", StartedAt: now},
		Run{ID: "a3", Flow: "a", Outcome: "failed", StartedAt: now}, // the same second: the later id
		Run{ID: "b1", Flow: "b", Outcome: "running", StartedAt: now},
		Run{ID: "plain", JobID: "nightly", Outcome: "done", StartedAt: now})
	got, err := s.V4LastFlowRuns(context.Background())
	if err != nil || len(got) != 2 || got["a"].ID != "a3" || got["b"].ID != "b1" {
		t.Errorf("last flow runs %v (%v), want a3 and b1", got, err)
	}
}
