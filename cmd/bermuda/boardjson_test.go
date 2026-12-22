package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/alog"
	"github.com/bon5co/bermuda/v4/internal/checklist"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// boardJSONEnv points bermuda at a store of its own and pins the backend, so the
// snapshot probes for no herdr on the machine running the suite.
func boardJSONEnv(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	t.Setenv("BERMUDA_STATE_DIR", dir)
	t.Setenv("BERMUDA_MEMORY_DIR", "")
	t.Setenv("BERMUDA_HERDR", "hc")
	return dir
}

func boardJSONStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func snapshotNow(t *testing.T) *boardSnapshot {
	t.Helper()
	snap, err := takeBoardSnapshot(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func boardPutRun(t *testing.T, s *store.Store, r store.Run) {
	t.Helper()
	if err := s.PutRun(context.Background(), r); err != nil {
		t.Fatal(err)
	}
}

func boardPutJob(t *testing.T, s *store.Store, j store.Job) {
	t.Helper()
	if err := s.PutJob(context.Background(), j); err != nil {
		t.Fatal(err)
	}
}

func runIn(snap *boardSnapshot, id string) *boardRun {
	for i := range snap.Runs {
		if snap.Runs[i].ID == id {
			return &snap.Runs[i]
		}
	}
	return nil
}

// A window that polls must be able to ask on a machine where bermuda never ran,
// and asking must not be what creates a store there.
func TestBoardJSONFreshStoreIsReportedNotCreated(t *testing.T) {
	dir := boardJSONEnv(t)
	snap := snapshotNow(t)
	if !snap.Fresh || snap.Scheduler.Running || snap.NeedsYou != 0 {
		t.Errorf("fresh store read as fresh=%v running=%v needs=%d", snap.Fresh, snap.Scheduler.Running, snap.NeedsYou)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the snapshot created %s (stat: %v)", dir, err)
	}
	// Lists are lists, never null: a reader that maps over them must not need to
	// know which ones happened to be empty.
	raw, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, list := range []string{"runs", "jobs", "flows", "threads", "checklists", "alog", "improve", "errors"} {
		if !strings.Contains(string(raw), `"`+list+`":[]`) {
			t.Errorf("%s is not an empty list in %s", list, raw)
		}
	}
}

// The command itself: one JSON document on stdout, and no scheduler, log or pane
// left behind by having asked.
func TestBoardJSONCommandPrintsOneDocumentAndStartsNothing(t *testing.T) {
	dir := boardJSONEnv(t)
	// Nothing answers on this path, so a call to herdr would fail the command.
	t.Setenv("BERMUDA_HC_BIN", filepath.Join(t.TempDir(), "no-hc"))
	boardPutJob(t, boardJSONStore(t), store.Job{ID: "nightly", Prompt: "p", Enabled: true,
		Schedule: store.ScheduleCron, CronExpr: "* * * * *"})

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = w
	cmdErr := boardCmd([]string{"--json"})
	os.Stdout = stdout
	w.Close()
	if cmdErr != nil {
		t.Fatal(cmdErr)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	var snap boardSnapshot
	if err := json.Unmarshal(out, &snap); err != nil {
		t.Fatalf("not one JSON document: %v\n%s", err, out)
	}
	if n := strings.Count(string(out), "\n"); n != 1 {
		t.Errorf("%d lines, want 1", n)
	}
	if snap.Schema != boardJSONSchema || snap.StateDir != dir || snap.Bin == "" || snap.Version == "" {
		t.Errorf("header = %d %q %q %q", snap.Schema, snap.StateDir, snap.Bin, snap.Version)
	}
	if snap.Backend.Name != "hc" || snap.Backend.Error != "" {
		t.Errorf("backend = %+v", snap.Backend)
	}
	if snap.Scheduler.Running || Running() {
		t.Error("a scheduler is running after a read")
	}
	if _, err := os.Stat(filepath.Join(dir, "bermuda.log")); !os.IsNotExist(err) {
		t.Errorf("a background role was started: bermuda.log exists (%v)", err)
	}
}

// With nothing in the environment to say which herdr this is, the snapshot asks
// none of them: hc starts its core to answer.
func TestBoardJSONAsksNoHerdr(t *testing.T) {
	boardJSONEnv(t)
	bin := t.TempDir()
	asked := filepath.Join(bin, "asked")
	for _, name := range []string{"herdr", "hc"} {
		script := "#!/bin/sh\necho " + name + " >> '" + asked + "'\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	for _, name := range []string{"BERMUDA_HERDR", "BERMUDA_HC_BIN", "HERDR_BIN_PATH", "HC_TERMINAL_ID", "HERDR_PANE_ID", "HERDR_SOCKET_PATH"} {
		t.Setenv(name, "")
	}
	if snap := snapshotNow(t); snap.Backend != (boardBackend{}) {
		t.Errorf("backend = %+v, want none named", snap.Backend)
	}
	if out, err := os.ReadFile(asked); err == nil {
		t.Errorf("the snapshot ran: %s", out)
	}
	t.Setenv("BERMUDA_HERDR", "nope")
	if snap := snapshotNow(t); snap.Backend.Error == "" {
		t.Error("a bad BERMUDA_HERDR went unreported")
	}
}

// Everything a pane draws, read back from one seeded store.
func TestBoardJSONSnapshot(t *testing.T) {
	dir := boardJSONEnv(t)
	ctx := context.Background()
	s := boardJSONStore(t)
	now := time.Now().Truncate(time.Second)

	boardPutJob(t, s, store.Job{ID: "nightly", Name: "Nightly triage", Prompt: "p", Enabled: true,
		Schedule: store.ScheduleCron, CronExpr: "0 4 * * *"})
	boardPutJob(t, s, store.Job{ID: "paused", Prompt: "p", Schedule: store.ScheduleInterval, IntervalSeconds: 3600})
	at := now.Add(-time.Hour)
	boardPutJob(t, s, store.Job{ID: "once", Prompt: "p", Schedule: store.ScheduleOnce, RunAt: &at})

	ended := now.Add(-50 * time.Minute)
	boardPutRun(t, s, store.Run{ID: "r-once", JobID: "once", Outcome: "done", StartedAt: at, EndedAt: &ended})
	boardPutRun(t, s, store.Run{ID: "r-live", JobID: "nightly", Outcome: "running", StartedAt: now.Add(-time.Minute),
		TabID: "hc:t7", AgentName: "bm-nightly"})
	if _, err := s.NewThread(ctx, "flows-triage-a1", "triage"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ThreadPost(ctx, store.ThreadMessage{Thread: "flows-triage-a1", Kind: store.KindNote,
		By: store.Identity{Name: "ada"}, Body: "the failure is in the shim"}); err != nil {
		t.Fatal(err)
	}
	boardPutRun(t, s, store.Run{ID: "r-flow", JobID: "triage", Flow: "triage", Input: "report 12", Outcome: "parked",
		ParkReason: "no_result", Note: "1/2 steps ok", StartedAt: now.Add(-30 * time.Minute), EndedAt: &ended,
		Space: "hc:vs-triage", Thread: "flows-triage-a1"})
	for i, st := range []store.RunStep{
		{StepID: "assess", Kind: "agent", Outcome: "done", Note: "real", StartedAt: at, EndedAt: &ended},
		{StepID: "patch", Kind: "agent", Outcome: "parked", ParkReason: "no_result", StartedAt: ended},
		{StepID: "verify", Kind: "run", Outcome: "pending"},
	} {
		st.RunID, st.Index = "r-flow", i
		if err := s.PutRunStep(ctx, st); err != nil {
			t.Fatal(err)
		}
	}

	flows := filepath.Join(dir, "flows")
	if err := os.MkdirAll(flows, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"triage.yml": "about: triage a report\ninput: a report\nsteps:\n  - id: assess\n    agent: look at {{input}}\n",
		"broken.yml": "about: x\nstepz: []\n",
		"notes.txt":  "not a flow",
	} {
		if err := os.WriteFile(filepath.Join(flows, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	page, err := checklist.New(checkDir(), "Ship the widget", "", now)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []checklist.Entry{{Text: "open the PR"}, {Text: "write the notes"},
		{Text: "merge it", BlockedOn: "sam", Why: "needs a review"}} {
		if _, err := checklist.Add(page.Path, e); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := checklist.Set(page.Path, "open the PR", true); err != nil {
		t.Fatal(err)
	}
	if _, err := alog.Write(alog.Dir(dir), alog.Entry{Repo: "acme/widget", Branch: "main",
		Topic: "Release", Body: "Cut release-42."}); err != nil {
		t.Fatal(err)
	}

	snap := snapshotNow(t)
	if snap.Fresh || snap.NeedsYou != 2 || len(snap.Errors) != 0 {
		t.Errorf("fresh=%v needs_you=%d errors=%v, want false, 2 (a run and an item), none", snap.Fresh, snap.NeedsYou, snap.Errors)
	}

	jobs := map[string]boardJob{}
	for _, j := range snap.Jobs {
		jobs[j.ID] = j
	}
	if j := jobs["nightly"]; j.Name != "Nightly triage" || j.Schedule != "0 4 * * *" || j.NextRun == nil ||
		!j.NextRun.After(now) || j.Last == nil || j.Last.Outcome != "running" {
		t.Errorf("nightly = %+v", j)
	}
	if j := jobs["paused"]; j.Name != "paused" || j.Enabled || j.NextRun != nil || j.Last != nil || j.Schedule != "every 1h0m0s" {
		t.Errorf("paused = %+v", j)
	}
	if !jobs["once"].Finished || jobs["nightly"].Finished {
		t.Error("only the one-shot that ran is finished")
	}

	if len(snap.Runs) != 3 || snap.Runs[0].ID != "r-live" || snap.Runs[2].ID != "r-once" {
		t.Fatalf("runs are not newest first: %+v", snap.Runs)
	}
	if r := runIn(snap, "r-live"); r.Terminal != "hc:t7" || r.JobName != "Nightly triage" || r.IsFlow || r.EndedAt != nil || r.NeedsYou {
		t.Errorf("live run = %+v", r)
	}
	r := runIn(snap, "r-flow")
	if !r.IsFlow || !r.NeedsYou || !r.SpaceOpen || r.Space != "hc:vs-triage" || r.ParkReason != "no_result" || r.Input != "report 12" {
		t.Errorf("flow run = %+v", r)
	}
	if len(r.Steps) != 3 || r.Steps[1].ParkReason != "no_result" || r.Steps[2].StartedAt != nil {
		t.Errorf("steps = %+v", r.Steps)
	}

	if len(snap.Flows) != 2 || snap.Totals.Flows != 2 {
		t.Fatalf("flows = %+v", snap.Flows)
	}
	broken, triage := snap.Flows[0], snap.Flows[1]
	if broken.ID != "broken" || !strings.Contains(broken.Error, "stepz") || strings.Contains(broken.Error, dir) {
		t.Errorf("a flow that does not parse = %+v", broken)
	}
	if triage.Error != "" || triage.Steps != 1 || triage.Last == nil || triage.Last.Run != "r-flow" {
		t.Errorf("triage = %+v", triage)
	}

	if len(snap.Threads) != 2 || snap.Threads[0].ID != "flows-triage-a1" || snap.Threads[0].Messages != 1 || snap.Threads[1].LastAt != nil {
		t.Errorf("threads = %+v", snap.Threads)
	}
	if len(snap.Checklists) != 1 {
		t.Fatalf("checklists = %+v", snap.Checklists)
	}
	c := snap.Checklists[0]
	if c.Title != "Ship the widget" || c.Done != 1 || c.Total != 3 || c.Blocked != 1 || len(c.Open) != 2 ||
		c.Open[0].BlockedOn != "sam" || c.Open[0].Why != "needs a review" {
		t.Errorf("checklist = %+v", c)
	}
	if len(snap.ALog) != 1 || snap.ALog[0].Body != "Cut release-42." || snap.ALog[0].Created.IsZero() {
		t.Errorf("alog = %+v", snap.ALog)
	}
}

// Parked is for ever in the store; needing somebody is not.
func TestBoardJSONNeedsYou(t *testing.T) {
	boardJSONEnv(t)
	ctx := context.Background()
	s := boardJSONStore(t)
	now := time.Now()
	ago := func(min int) time.Time { return now.Add(-time.Duration(min) * time.Minute) }
	for _, id := range []string{"settled", "repeat", "waiting", "answered"} {
		boardPutJob(t, s, store.Job{ID: id, Prompt: "p"})
	}
	for _, id := range []string{"flows-open", "flows-closed"} {
		if _, err := s.NewThread(ctx, id, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.CloseThread(ctx, "flows-closed", now); err != nil {
		t.Fatal(err)
	}
	answered := t.TempDir()
	if err := os.WriteFile(filepath.Join(answered, "result.json"), []byte(`{"status":"ok","note":"done"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	parked := func(id, job, reason string, min int) store.Run {
		return store.Run{ID: id, JobID: job, Outcome: "parked", ParkReason: reason, StartedAt: ago(min)}
	}
	flowRun := func(id, input, thread string, min int) store.Run {
		r := parked(id, "triage", "no_result", min)
		r.Flow, r.Input, r.Thread, r.Space = "triage", input, thread, "hc:vs-"+id
		return r
	}
	old := parked("answered-1", "answered", "blocked", 40)
	old.RunDir = answered
	for _, r := range []store.Run{
		parked("settled-1", "settled", "timeout", 50),
		{ID: "settled-2", JobID: "settled", Outcome: "done", StartedAt: ago(40)},
		{ID: "settled-3", JobID: "settled", Outcome: "failed", StartedAt: ago(30)},
		parked("repeat-1", "repeat", "timeout", 50),
		parked("repeat-2", "repeat", "timeout", 40),
		parked("repeat-3", "repeat", "timeout", 30),
		{ID: "waiting-1", JobID: "waiting", Outcome: "done", StartedAt: ago(50)},
		parked("waiting-2", "waiting", "blocked", 40),
		{ID: "waiting-3", JobID: "waiting", Outcome: "running", StartedAt: ago(5)},
		old,
		parked("gone-1", "gone", "no_result", 40),
		parked("gone-2", "gone-blocked", "blocked", 40),
		flowRun("flow-a", "report 1", "flows-open", 40),
		flowRun("flow-b", "report 2", "flows-open", 30),
		{ID: "flow-c", JobID: "triage", Flow: "triage", Input: "report 2", Outcome: "done", StartedAt: ago(20)},
		flowRun("flow-d", "report 3", "flows-closed", 30),
	} {
		boardPutRun(t, s, r)
	}

	snap := snapshotNow(t)
	want := map[string]int{"repeat-3": 2, "waiting-2": 0, "gone-2": 0, "flow-a": 0}
	for _, r := range snap.Runs {
		earlier, wanted := want[r.ID]
		if r.NeedsYou != wanted || r.Earlier != earlier {
			t.Errorf("%s: needs_you=%v earlier=%d, want %v %d", r.ID, r.NeedsYou, r.Earlier, wanted, earlier)
		}
	}
	if snap.NeedsYou != len(want) {
		t.Errorf("needs_you = %d, want %d", snap.NeedsYou, len(want))
	}
	if runIn(snap, "flow-d").SpaceOpen || !runIn(snap, "flow-a").SpaceOpen {
		t.Error("a space is open until its thread is closed")
	}
}

// A store that has been running for a year costs what a new one does, and the
// runs that matter are not what the bound drops.
func TestBoardJSONIsBounded(t *testing.T) {
	dir := boardJSONEnv(t)
	ctx := context.Background()
	s := boardJSONStore(t)
	now := time.Now()
	long := strings.Repeat("é", 5000)

	boardPutJob(t, s, store.Job{ID: "old-parked", Prompt: "p"})
	boardPutRun(t, s, store.Run{ID: "old-parked-1", JobID: "old-parked", Outcome: "parked", ParkReason: "timeout", StartedAt: now.Add(-240 * time.Hour)})
	boardPutRun(t, s, store.Run{ID: "old-live-1", JobID: "old-parked", Outcome: "running", StartedAt: now.Add(-200 * time.Hour)})
	for i := range boardJSONRuns + 30 {
		boardPutRun(t, s, store.Run{ID: fmt.Sprintf("busy-%03d", i), JobID: "busy", Outcome: "done", Note: long,
			StartedAt: now.Add(-time.Duration(i) * time.Minute)})
	}
	for i := range boardJSONJobs + 5 {
		boardPutJob(t, s, store.Job{ID: fmt.Sprintf("job-%03d", i), Prompt: "p"})
	}
	for i := range boardJSONThreads + 5 {
		if _, err := s.NewThread(ctx, fmt.Sprintf("thread-%d", i), long); err != nil {
			t.Fatal(err)
		}
	}
	for i := range boardJSONChecklists + 2 {
		page, err := checklist.New(checkDir(), fmt.Sprintf("page %d", i), "", now)
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			if _, err := checklist.Add(page.Path, checklist.Entry{Text: "one"}); err != nil {
				t.Fatal(err)
			}
			continue
		}
		var lines strings.Builder
		for n := range boardJSONItems + 10 {
			fmt.Fprintf(&lines, "- [ ] item %d\n", n)
		}
		lines.WriteString("- [ ] last — BLOCKED: sam (a key)\n")
		if err := os.WriteFile(page.Path, []byte("# page 0\n\n"+lines.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i := range boardJSONALog + 3 {
		if _, err := alog.Write(alog.Dir(dir), alog.Entry{Repo: "acme/widget", Branch: "main",
			Topic: fmt.Sprintf("entry %d", i), Body: "ok"}); err != nil {
			t.Fatal(err)
		}
	}

	snap := snapshotNow(t)
	if len(snap.Runs) != boardJSONRuns+2 || runIn(snap, "old-parked-1") == nil || runIn(snap, "old-live-1") == nil {
		t.Errorf("%d runs, want the newest %d plus the parked and the running one", len(snap.Runs), boardJSONRuns)
	}
	if note := []rune(snap.Runs[0].Note); len(note) != boardJSONText || note[len(note)-1] != '…' {
		t.Errorf("a note of 5000 characters came out as %d", len(note))
	}
	for name, got := range map[string][3]int{
		"jobs":    {len(snap.Jobs), boardJSONJobs, snap.Totals.Jobs - boardJSONJobs - 6},
		"threads": {len(snap.Threads), boardJSONThreads, snap.Totals.Threads - boardJSONThreads - 6},
		// One more than the bound: the oldest waits on sam, and one that waits is always listed.
		"checklists": {len(snap.Checklists), boardJSONChecklists + 1, snap.Totals.Checklists - boardJSONChecklists - 2},
		"alog":       {len(snap.ALog), boardJSONALog, snap.Totals.ALog - boardJSONALog - 3},
	} {
		if got[0] != got[1] || got[2] != 0 {
			t.Errorf("%s: %d listed, want %d; total is off by %d", name, got[0], got[1], got[2])
		}
	}
	for _, c := range snap.Checklists {
		if c.Title == "page 0" && (len(c.Open) != boardJSONItems || c.Open[0].BlockedOn != "sam") {
			t.Errorf("page 0 lists %d items starting with %+v; the blocked one must survive the bound", len(c.Open), c.Open[0])
		}
	}
}
