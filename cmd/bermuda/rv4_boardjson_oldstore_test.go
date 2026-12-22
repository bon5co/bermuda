package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

// docs/board.md: "It is a read." Looking at a store an older bermuda made must not
// rewrite it: the pane asks every 5 seconds, whatever else the person decided about
// upgrading. Before v4.0.0 nothing that only looks ran by itself.
func TestRV4BoardJSONDoesNotRewriteAnOldStore(t *testing.T) {
	dir := boardJSONEnv(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "bermuda.db")
	columns := func() (n int) {
		db, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if n == 0 {
			_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS jobs (id TEXT PRIMARY KEY, prompt TEXT NOT NULL,
				cwd TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL DEFAULT 'claude', created_at INTEGER NOT NULL)`)
		}
		if err := db.QueryRow("SELECT count(*) FROM pragma_table_info('jobs')").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := columns()
	snapshotNow(t)
	if after := columns(); after != before {
		t.Errorf("reading the board changed the jobs table from %d to %d columns", before, after)
	}
}
