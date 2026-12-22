package store

// Reading a store without touching it, for a reader that asks every few seconds
// and must be nobody's reason to wait, and must not be what upgrades a store.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"modernc.org/sqlite"
)

// What SQLite answers where it cannot make the files that go with a WAL database:
// SQLITE_CANTOPEN, the primary code, and SQLITE_READONLY_DIRECTORY, an extended one.
const (
	v4CantOpen          = 14
	v4ReadOnlyDirectory = 1544
)

// v4ReadTables are the tables the reads of a V4OpenRead store use.
var v4ReadTables = []string{"jobs", "runs", "run_steps", "threads", "thread_messages"}

// V4OpenRead opens the store in dir to read it and nothing else. It creates and
// migrates nothing, takes no write lock, and does not wait for a process that holds
// it: in WAL mode a reader never does. What is still only in the -wal file is read
// like the rest.
//
// A store an older bermuda wrote is read as it is. What it has no table or column for
// comes out as Open would have filled it in, V4Old is true, and the file keeps its
// old shape. Only the reads work on what this returns.
func V4OpenRead(ctx context.Context, dir string) (*Store, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "bermuda.db")
	s, err := v4OpenRead(ctx, path, "mode=ro")
	if v4NoPlaceForWAL(err) {
		// A WAL database wants its -shm file, which cannot be made where nothing can
		// be written. Where no -wal is left either, everything is in the database file
		// and nobody here can change it, which is what immutable asks for.
		wal, serr := os.Stat(path + "-wal")
		switch {
		case serr == nil && wal.Size() > 0:
			return nil, fmt.Errorf("%s-wal holds changes that can only be read where %s can be written: %w", path, dir, err)
		case serr == nil || errors.Is(serr, os.ErrNotExist):
			s, err = v4OpenRead(ctx, path, "mode=ro&immutable=1")
		}
	}
	return s, err
}

func v4NoPlaceForWAL(err error) bool {
	var se *sqlite.Error
	return errors.As(err, &se) && (se.Code()&0xff == v4CantOpen || se.Code() == v4ReadOnlyDirectory)
}

func v4OpenRead(ctx context.Context, path, mode string) (*Store, error) {
	// A URI, because that is the only way to say mode=ro; escaped, because a path can
	// hold a ? or a %. temp_store: a place that cannot be written may be all there is.
	file := filepath.ToSlash(path)
	if !strings.HasPrefix(file, "/") {
		file = "/" + file // C:/...
	}
	dsn := (&url.URL{Scheme: "file", Path: file}).String() + "?" + mode + "&_pragma=busy_timeout(5000)&_pragma=temp_store(2)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// One connection: the views below and query_only belong to a connection.
	db.SetMaxOpenConns(1)
	old, err := v4FillIn(ctx, db)
	if err == nil {
		_, err = db.ExecContext(ctx, "PRAGMA query_only=1")
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db, V4Old: old}, nil
}

// v4Column is a column and what a row that has none gets, as SQL.
type v4Column struct{ name, fill string }

// v4FillIn puts a temporary view in front of every table that lacks something this
// version reads, so the same queries work on an older store. The views live in the
// connection's own temporary database; the file is not touched. old says whether
// there was anything to fill in.
func v4FillIn(ctx context.Context, db *sql.DB) (old bool, err error) {
	has := map[string]map[string]bool{}
	for _, table := range v4ReadTables {
		columns, err := v4Columns(ctx, db, table)
		if err != nil {
			return false, err
		}
		has[table] = map[string]bool{}
		for _, c := range columns {
			has[table][c.name] = true
		}
	}
	want, err := v4CurrentColumns(ctx)
	if err != nil {
		return false, err
	}
	for _, table := range v4ReadTables {
		var pick []string
		missing := false
		for _, c := range want[table] {
			if has[table][c.name] {
				pick = append(pick, c.name)
				continue
			}
			missing = true
			pick = append(pick, c.fill+" AS "+c.name)
		}
		if !missing {
			continue
		}
		old = true
		from := " FROM main." + table
		if len(has[table]) == 0 {
			from = " WHERE 0"
		}
		// Every name and default here comes from this package's own schema.
		if _, err := db.ExecContext(ctx, "CREATE TEMP VIEW "+table+" AS SELECT "+strings.Join(pick, ", ")+from); err != nil {
			return old, fmt.Errorf("read an older store: %w", err)
		}
	}
	return old, nil
}

// v4CurrentColumns is what the tables look like in a store of this version, asked of
// an empty one in memory that went through the same migrations as every other. A
// list written down here would be a second copy of the schema.
func v4CurrentColumns(ctx context.Context) (map[string][]v4Column, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return nil, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, step := range []func(*sql.DB) error{execSchema, migrate, migrateThreads} {
		if err := step(db); err != nil {
			return nil, err
		}
	}
	out := map[string][]v4Column{}
	for _, table := range v4ReadTables {
		if out[table], err = v4Columns(ctx, db, table); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// v4Columns is a table's columns in order, none for a table that is not there.
func v4Columns(ctx context.Context, db *sql.DB, table string) ([]v4Column, error) {
	rows, err := db.QueryContext(ctx, "SELECT name, COALESCE(dflt_value, 'NULL') FROM pragma_table_info(?)", table)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []v4Column
	for rows.Next() {
		var c v4Column
		if err := rows.Scan(&c.name, &c.fill); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// V4Waiting is a parked run that stands for a piece of work nobody has dealt with,
// and how many older runs of that work parked behind it.
type V4Waiting struct {
	Run
	Earlier int
}

// V4Unsettled is every piece of work that is stuck on a parked run, newest first,
// each by its newest one. All of them, however old and however many runs of other
// jobs parked since: a bound here would hide the oldest, which has waited longest.
//
// Parked is for ever in the store, so these are the ones for which nothing has
// happened since that settles them:
//
//   - the same work has not finished in a later run. Work is a job, or a flow called
//     directly, and the input it was given: a run for one report does not settle a run
//     for another;
//   - a flow run's thread is still open. Closing its space closes it, which is how a
//     person says they have seen the run;
//   - a plain run's job still exists. Without one it cannot be run again, unless an
//     agent is still sitting there blocked.
func (s *Store) V4Unsettled(ctx context.Context) ([]V4Waiting, error) {
	rows, err := s.db.QueryContext(ctx, `
		WITH done AS (
		  SELECT job_id, flow_input, MAX(started_at) AS at FROM runs
		  WHERE outcome = ? GROUP BY job_id, flow_input
		), stuck AS (
		  SELECT r.id,
		    ROW_NUMBER() OVER (PARTITION BY r.job_id, r.flow_input ORDER BY r.started_at DESC, r.id DESC) AS nth,
		    COUNT(*) OVER (PARTITION BY r.job_id, r.flow_input) AS n
		  FROM runs r
		  LEFT JOIN done d ON d.job_id = r.job_id AND d.flow_input = r.flow_input
		  WHERE r.outcome = ? AND (d.at IS NULL OR d.at < r.started_at)
		    AND CASE WHEN r.flow_id <> ''
		      THEN r.thread_id = '' OR r.thread_id IN (SELECT id FROM threads WHERE closed_at IS NULL)
		      ELSE r.park_reason = 'blocked' OR r.job_id IN (SELECT id FROM jobs) END
		)
		SELECT `+runColumns+`, (SELECT n - 1 FROM stuck WHERE stuck.id = runs.id) FROM runs
		WHERE id IN (SELECT id FROM stuck WHERE nth = 1)
		ORDER BY started_at DESC, id DESC`, OutcomeDone, StepParked)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []V4Waiting
	for rows.Next() {
		var w V4Waiting
		w.Run, err = scanRun(v4WithExtra{rows, &w.Earlier})
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// v4WithExtra scans a row that has one more column behind the ones asked for.
type v4WithExtra struct {
	row   interface{ Scan(...any) error }
	extra any
}

func (e v4WithExtra) Scan(dest ...any) error { return e.row.Scan(append(dest, e.extra)...) }

// V4LastFlowRuns is every flow's most recent run, keyed by flow id, whichever job or
// person started it.
func (s *Store) V4LastFlowRuns(ctx context.Context) (map[string]Run, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+runColumns+` FROM runs WHERE id IN (
		  SELECT id FROM (
		    SELECT id, ROW_NUMBER() OVER (PARTITION BY flow_id ORDER BY started_at DESC, id DESC) AS nth
		    FROM runs WHERE flow_id <> '')
		  WHERE nth = 1)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Run{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out[r.Flow] = r
	}
	return out, rows.Err()
}

// V4RunCount is how many runs are on record.
func (s *Store) V4RunCount(ctx context.Context) (n int, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM runs").Scan(&n)
	return n, err
}
