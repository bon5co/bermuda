package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/bon5co/bermuda/v4/internal/alog"
	"github.com/bon5co/bermuda/v4/internal/checklist"
	"github.com/bon5co/bermuda/v4/internal/flow"
	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/runner"
	"github.com/bon5co/bermuda/v4/internal/sched"
	"github.com/bon5co/bermuda/v4/internal/store"
	"github.com/bon5co/bermuda/v4/internal/version"
)

// "bermuda board --json" is the board for a program that draws its own: one
// process, one JSON document, everything a refresh needs.
//
// It is a read. It revives no scheduler, claims no pane, names no tab and does
// not need a terminal, which is what separates it from opening the board: a
// window that polls every few seconds must not be what starts things. On a
// machine where bermuda has never run it reports an empty store and leaves the
// disk as it found it.

// boardJSONSchema is raised when a field changes meaning or goes away. Adding a
// field does not raise it.
const boardJSONSchema = 1

// Every list is bounded, because the reader polls: a store that has been running
// for a year must cost what a new one does. A list that was cut says so through
// "totals", and the bounds are documented in docs/board.md.
const (
	boardJSONRuns       = 50  // newest runs, before the ones below are added
	boardJSONLive       = 50  // running runs, however old
	boardJSONNeeds      = 50  // parked runs that need somebody, however old
	boardJSONSteps      = 40  // steps of one flow run
	boardJSONJobs       = 200 // jobs, favorites first
	boardJSONFlows      = 100 // flow files, by id
	boardJSONThreads    = 50  // open threads, latest activity first
	boardJSONALog       = 30  // A.LOG entries, newest first
	boardJSONChecklists = 30  // checklists with something open, latest touch first
	boardJSONItems      = 40  // open items of one checklist, blocked ones first
	boardJSONText       = 600 // characters of any one free-text field
	// boardJSONScan is how many parked runs are looked at to find the ones that
	// still need somebody. It is what reconcile looks at too.
	boardJSONScan = 200
)

type boardSnapshot struct {
	Schema      int       `json:"schema"`
	GeneratedAt time.Time `json:"generated_at"`
	Version     string    `json:"version"`
	// Bin and StateDir let the reader run the same bermuda against the same
	// store from an environment that has neither on its PATH nor in its
	// variables, which is what a herdr-core terminal is.
	Bin      string `json:"bin"`
	StateDir string `json:"state_dir"`
	// Fresh is true when there is no store yet.
	Fresh     bool           `json:"fresh"`
	Scheduler boardScheduler `json:"scheduler"`
	Backend   boardBackend   `json:"backend"`
	// NeedsYou counts what is waiting on a person: runs marked needs_you and
	// blocked checklist items, including any the bounds left out.
	NeedsYou   int              `json:"needs_you"`
	Runs       []boardRun       `json:"runs"`
	Jobs       []boardJob       `json:"jobs"`
	Flows      []boardFlow      `json:"flows"`
	Threads    []boardThread    `json:"threads"`
	Checklists []boardChecklist `json:"checklists"`
	ALog       []boardALog      `json:"alog"`
	Totals     boardTotals      `json:"totals"`
	// Errors names files that could not be read. What could be read is still in
	// the lists: one bad file must not blank a board.
	Errors []string `json:"errors"`
}

type boardScheduler struct {
	Running bool `json:"running"`
	// Stopped is true after "bermuda stop": only "bermuda start" undoes it.
	Stopped bool `json:"stopped"`
}

type boardBackend struct {
	Name   string `json:"name"`
	Reason string `json:"reason,omitempty"`
	Error  string `json:"error,omitempty"`
}

type boardRun struct {
	ID         string     `json:"id"`
	Job        string     `json:"job"`
	JobName    string     `json:"job_name"`
	Trigger    string     `json:"trigger"`
	Outcome    string     `json:"outcome"`
	ParkReason string     `json:"park_reason,omitempty"`
	Note       string     `json:"note,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	EndedAt    *time.Time `json:"ended_at"`
	// Terminal is the id the run's agent was given: "hc:t7" under herdr-core,
	// "w1:t7" under the herdr TUI, "" when none is recorded. A flow run has none
	// of its own; its steps' terminals carry the run id in their labels.
	Terminal string `json:"terminal,omitempty"`
	Agent    string `json:"agent,omitempty"`
	IsFlow   bool   `json:"is_flow"`
	Flow     string `json:"flow,omitempty"`
	Input    string `json:"input,omitempty"`
	// Space is the space a flow run opened, and SpaceOpen whether it is still
	// waiting to be closed. Closing it is how a person acknowledges a parked run.
	Space     string `json:"space,omitempty"`
	SpaceOpen bool   `json:"space_open"`
	Thread    string `json:"thread,omitempty"`
	// NeedsYou marks a parked run nobody has dealt with; see runsNeedingYou.
	// Earlier is how many older runs parked the same way behind it.
	NeedsYou bool        `json:"needs_you"`
	Earlier  int         `json:"earlier,omitempty"`
	Steps    []boardStep `json:"steps,omitempty"`
}

type boardStep struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Outcome    string     `json:"outcome"`
	ParkReason string     `json:"park_reason,omitempty"`
	Note       string     `json:"note,omitempty"`
	Agent      string     `json:"agent,omitempty"`
	StartedAt  *time.Time `json:"started_at"`
	EndedAt    *time.Time `json:"ended_at"`
}

type boardJob struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Schedule    string `json:"schedule"`
	Enabled     bool   `json:"enabled"`
	Favorite    bool   `json:"favorite"`
	// Finished marks a one-shot whose work is done; the board hides these.
	Finished bool       `json:"finished"`
	Flow     string     `json:"flow,omitempty"`
	Model    string     `json:"model"`
	NextRun  *time.Time `json:"next_run"`
	// Last is the job's most recent run, null when it has never run.
	Last *boardLast `json:"last"`
}

type boardLast struct {
	Run        string    `json:"run"`
	Outcome    string    `json:"outcome"`
	ParkReason string    `json:"park_reason,omitempty"`
	StartedAt  time.Time `json:"started_at"`
}

type boardFlow struct {
	ID    string `json:"id"`
	About string `json:"about,omitempty"`
	Input string `json:"input,omitempty"`
	Steps int    `json:"steps"`
	// Error is why the file does not parse. Such a flow cannot run.
	Error string     `json:"error,omitempty"`
	Last  *boardLast `json:"last"`
}

type boardThread struct {
	ID       string     `json:"id"`
	About    string     `json:"about,omitempty"`
	Messages int        `json:"messages"`
	LastAt   *time.Time `json:"last_at"`
}

type boardChecklist struct {
	Name    string     `json:"name"`
	Title   string     `json:"title"`
	Repo    string     `json:"repo,omitempty"`
	Branch  string     `json:"branch,omitempty"`
	Done    int        `json:"done"`
	Total   int        `json:"total"`
	Blocked int        `json:"blocked"`
	Updated *time.Time `json:"updated"`
	// Open is the items not ticked yet, the blocked ones first.
	Open []boardItem `json:"open"`
}

type boardItem struct {
	Index     int    `json:"index"`
	Text      string `json:"text"`
	BlockedOn string `json:"blocked_on,omitempty"`
	Why       string `json:"why,omitempty"`
}

type boardALog struct {
	ID      string    `json:"id"`
	Repo    string    `json:"repo"`
	Branch  string    `json:"branch"`
	Topic   string    `json:"topic"`
	Body    string    `json:"body"`
	Created time.Time `json:"created"`
}

// boardTotals is how many of each there are before the bounds. Checklists counts
// those with something open.
type boardTotals struct {
	Jobs       int `json:"jobs"`
	Flows      int `json:"flows"`
	Threads    int `json:"threads"`
	Checklists int `json:"checklists"`
	ALog       int `json:"alog"`
}

// boardJSON prints the snapshot on one line.
func boardJSON(ctx context.Context, out io.Writer) error {
	snap, err := takeBoardSnapshot(ctx, time.Now())
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(snap)
}

// takeBoardSnapshot reads everything the snapshot holds as of now.
func takeBoardSnapshot(ctx context.Context, now time.Time) (*boardSnapshot, error) {
	bin, err := os.Executable()
	if err != nil {
		bin = ""
	}
	dir, err := filepath.Abs(stateDir())
	if err != nil {
		return nil, err
	}
	snap := &boardSnapshot{
		Schema: boardJSONSchema, GeneratedAt: now, Version: version.String(),
		Bin: bin, StateDir: dir,
		Runs: []boardRun{}, Jobs: []boardJob{}, Flows: []boardFlow{},
		Threads: []boardThread{}, Checklists: []boardChecklist{}, ALog: []boardALog{},
		Errors: []string{},
	}
	snap.Backend = readBoardBackend()
	// Asked only of a directory that exists: probing the lock creates it.
	if stateDirPresent() {
		snap.Scheduler = boardScheduler{Running: Running(), Stopped: stopped()}
	}
	snap.readFiles()

	if _, err := os.Stat(filepath.Join(dir, "bermuda.db")); errors.Is(err, os.ErrNotExist) {
		snap.Fresh = true
		return snap, nil
	}
	s, err := openStore()
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if err := snap.readStore(ctx, s, now); err != nil {
		return nil, err
	}
	return snap, nil
}

// readBoardBackend is the backend this process's environment names. When it
// names none, "bermuda herdr backend" would ask each herdr whether it is there,
// and hc answers that by starting its core, so the snapshot says it does not know.
// A bad BERMUDA_HERDR is reported rather than failing the read: jobs and records
// are readable without any herdr.
func readBoardBackend() boardBackend {
	sel, ok, err := herdr.SelectEnv()
	if err != nil {
		return boardBackend{Error: err.Error()}
	}
	if !ok {
		return boardBackend{}
	}
	return boardBackend{Name: sel.Name, Reason: sel.Reason}
}

// readFiles fills in the lists that live in files: flows, checklists and A.LOG.
func (b *boardSnapshot) readFiles() {
	b.readFlows()

	lists, bad := checklist.All(checkDir())
	for _, err := range bad {
		b.Errors = append(b.Errors, clip(err.Error()))
	}
	checklist.Newest(lists)
	for _, l := range lists {
		c := l.Counts()
		if c.Open() == 0 {
			continue
		}
		b.Totals.Checklists++
		b.NeedsYou += c.Blocked
		if len(b.Checklists) == boardJSONChecklists {
			continue
		}
		b.Checklists = append(b.Checklists, boardChecklist{
			Name: l.Name, Title: clip(l.Title), Repo: l.Repo, Branch: l.Branch,
			Done: c.Done, Total: c.Total, Blocked: c.Blocked,
			Updated: timeOrNil(l.Updated), Open: openItems(l),
		})
	}

	entries, err := alog.List(alog.Dir(stateDir()))
	if err != nil {
		b.Errors = append(b.Errors, clip(err.Error()))
	}
	b.Totals.ALog = len(entries)
	for _, e := range entries[:min(len(entries), boardJSONALog)] {
		b.ALog = append(b.ALog, boardALog{ID: e.ID, Repo: e.Repo, Branch: e.Branch,
			Topic: clip(e.Topic), Body: clip(e.Body), Created: e.Created})
	}
}

// openItems is a page's unticked items, the ones waiting on somebody first, so
// that the bound never cuts one of those in favour of an ordinary item.
func openItems(l checklist.List) []boardItem {
	open := []boardItem{}
	for _, it := range l.NumberedItems() {
		if !it.Done {
			open = append(open, boardItem{Index: it.Index, Text: clip(it.Text),
				BlockedOn: strings.TrimSpace(it.BlockedOn), Why: clip(it.Why)})
		}
	}
	sort.SliceStable(open, func(i, j int) bool {
		return open[i].BlockedOn != "" && open[j].BlockedOn == ""
	})
	return open[:min(len(open), boardJSONItems)]
}

// readFlows lists every flow file, the ones that do not parse included.
func (b *boardSnapshot) readFlows() {
	dir := flowDir()
	flows, bad := flow.List(dir)
	for _, f := range flows {
		b.Flows = append(b.Flows, boardFlow{ID: f.ID, About: clip(f.About),
			Input: clip(f.Input), Steps: len(f.Steps)})
	}
	if len(bad) > 0 {
		b.Flows = append(b.Flows, brokenFlows(dir, flows)...)
	}
	sort.SliceStable(b.Flows, func(i, j int) bool { return b.Flows[i].ID < b.Flows[j].ID })
	b.Totals.Flows = len(b.Flows)
	b.Flows = b.Flows[:min(len(b.Flows), boardJSONFlows)]
}

// brokenFlows names the files flow.List could not read, which it reports as
// errors without an id.
func brokenFlows(dir string, good []flow.Flow) []boardFlow {
	ok := map[string]bool{}
	for _, f := range good {
		ok[f.ID] = true
	}
	files, err := os.ReadDir(dir)
	if err != nil {
		return []boardFlow{{ID: filepath.Base(dir), Error: clip(err.Error())}}
	}
	var out []boardFlow
	for _, e := range files {
		id, isFlow := strings.CutSuffix(e.Name(), flow.Ext)
		if e.IsDir() || !isFlow || ok[id] {
			continue
		}
		if _, err := flow.Load(dir, id); err != nil {
			// The path is where the file always is; what is wrong with it is news.
			msg := strings.TrimPrefix(err.Error(), filepath.Join(dir, e.Name())+": ")
			out = append(out, boardFlow{ID: id, Error: clip(msg)})
		}
	}
	return out
}

// readStore fills in what lives in the database.
func (b *boardSnapshot) readStore(ctx context.Context, s *store.Store, now time.Time) error {
	jobs, err := s.Jobs(ctx)
	if err != nil {
		return err
	}
	last, err := s.LastRuns(ctx)
	if err != nil {
		return err
	}
	b.Totals.Jobs = len(jobs)
	names := map[string]string{}
	for i, j := range jobs {
		names[j.ID] = firstNonEmpty(j.Name, j.ID)
		if i < boardJSONJobs {
			b.Jobs = append(b.Jobs, boardJobOf(j, last, now))
		}
	}

	threads, err := s.Threads(ctx)
	if err != nil {
		return err
	}
	open := map[string]bool{}
	for _, t := range threads {
		open[t.ID] = true
	}
	b.Totals.Threads = len(threads)
	// Latest activity first, as the board's own thread row has it.
	sort.SliceStable(threads, func(i, j int) bool { return threads[i].LastAt.After(threads[j].LastAt) })
	for _, t := range threads[:min(len(threads), boardJSONThreads)] {
		b.Threads = append(b.Threads, boardThread{ID: t.ID, About: clip(t.About),
			Messages: t.Messages, LastAt: timeOrNil(t.LastAt)})
	}

	return b.readRuns(ctx, s, names, open)
}

func boardJobOf(j store.Job, last map[string]store.Run, now time.Time) boardJob {
	out := boardJob{ID: j.ID, Name: firstNonEmpty(j.Name, j.ID), Description: clip(j.Description),
		Schedule: j.ScheduleLabel(), Enabled: j.Enabled, Favorite: j.Favorite,
		Flow: j.Flow, Model: j.Model}
	var anchor time.Time
	if r, ok := last[j.ID]; ok {
		anchor = r.StartedAt
		out.Last = lastOf(r)
		out.Finished = j.Finished(&r)
	}
	if j.Enabled {
		out.NextRun = timeOrNil(sched.NextFire(j, anchor, now))
	}
	return out
}

func lastOf(r store.Run) *boardLast {
	return &boardLast{Run: r.ID, Outcome: r.Outcome, ParkReason: r.ParkReason, StartedAt: r.StartedAt}
}

// readRuns fills in the newest runs, plus every run still going and every parked
// one that needs somebody. Those two are why the list is not simply the newest
// fifty: a job that fires every minute pushes everything else out of that in an
// hour, and the run waiting on a person is the one that must not go.
func (b *boardSnapshot) readRuns(ctx context.Context, s *store.Store, names map[string]string, openThreads map[string]bool) error {
	newest, err := s.Runs(ctx, "", boardJSONRuns)
	if err != nil {
		return err
	}
	running, err := s.Runs(ctx, store.StepRunning, boardJSONLive)
	if err != nil {
		return err
	}
	needs, earlier, err := runsNeedingYou(ctx, s, names, openThreads)
	if err != nil {
		return err
	}
	b.NeedsYou += len(needs)
	needsYou := map[string]bool{}
	for _, r := range needs {
		needsYou[r.ID] = true
	}

	var runs []store.Run
	seen := map[string]bool{}
	for _, list := range [][]store.Run{newest, running, needs[:min(len(needs), boardJSONNeeds)]} {
		for _, r := range list {
			if !seen[r.ID] {
				seen[r.ID] = true
				runs = append(runs, r)
			}
		}
	}
	sort.SliceStable(runs, func(i, j int) bool {
		if runs[i].StartedAt.Equal(runs[j].StartedAt) {
			return runs[i].ID > runs[j].ID
		}
		return runs[i].StartedAt.After(runs[j].StartedAt)
	})

	ids := make([]string, len(runs))
	for i, r := range runs {
		ids[i] = r.ID
	}
	steps, err := s.RunStepsFor(ctx, ids)
	if err != nil {
		return err
	}
	lastFlow := map[string]*boardLast{}
	for _, r := range runs {
		if r.Flow != "" && lastFlow[r.Flow] == nil {
			lastFlow[r.Flow] = lastOf(r)
		}
		b.Runs = append(b.Runs, boardRun{
			ID: r.ID, Job: r.JobID, JobName: firstNonEmpty(names[r.JobID], r.JobID),
			Trigger: r.Trigger, Outcome: r.Outcome, ParkReason: r.ParkReason, Note: clip(r.Note),
			StartedAt: r.StartedAt, EndedAt: r.EndedAt,
			Terminal: r.TabID, Agent: r.AgentName,
			IsFlow: r.Flow != "", Flow: r.Flow, Input: clip(r.Input),
			Space: r.Space, SpaceOpen: r.Space != "" && (r.Thread == "" || openThreads[r.Thread]),
			Thread: r.Thread, NeedsYou: needsYou[r.ID], Earlier: earlier[r.ID],
			Steps: boardStepsOf(steps[r.ID]),
		})
	}
	for i := range b.Flows {
		b.Flows[i].Last = lastFlow[b.Flows[i].ID]
	}
	return nil
}

func boardStepsOf(steps []store.RunStep) []boardStep {
	var out []boardStep
	for _, st := range steps[:min(len(steps), boardJSONSteps)] {
		out = append(out, boardStep{ID: st.StepID, Kind: st.Kind, Outcome: st.Outcome,
			ParkReason: st.ParkReason, Note: clip(st.Note), Agent: st.AgentName,
			StartedAt: timeOrNil(st.StartedAt), EndedAt: st.EndedAt})
	}
	return out
}

// runsNeedingYou is the parked runs still waiting on a person, newest first, and
// for each how many older ones parked behind it.
//
// A parked run stays parked in the store for good, so "parked" alone is a count
// that only grows, and a warning that is always on is not one. These are the ones
// nobody has dealt with:
//
//   - the same work has not finished since. Work is a job and its input, so a
//     flow called for one report is not settled by a run for another;
//   - it is the newest of them. A job that parked five nights running is one thing
//     to look at, not five;
//   - a flow run's space has not been closed, which is how a person says they have
//     seen it. Closing it closes its thread;
//   - the agent has not written its result after all, which is what answering a
//     blocked one leads to;
//   - its job still exists. Without one a plain run cannot be run again, unless an
//     agent is still sitting there blocked.
func runsNeedingYou(ctx context.Context, s *store.Store, names map[string]string, openThreads map[string]bool) ([]store.Run, map[string]int, error) {
	parked, err := s.Runs(ctx, store.StepParked, boardJSONScan)
	if err != nil || len(parked) == 0 {
		return nil, nil, err
	}
	done, err := s.LastDone(ctx)
	if err != nil {
		return nil, nil, err
	}
	var out []store.Run
	earlier := map[string]int{}
	first := map[store.Work]string{}
	for _, r := range parked {
		work := r.Work()
		if at, ok := done[work]; ok && !at.Before(r.StartedAt) {
			continue
		}
		if r.Flow != "" {
			if r.Thread != "" && !openThreads[r.Thread] {
				continue
			}
		} else {
			if names[r.JobID] == "" && r.ParkReason != string(runner.ParkBlocked) {
				continue
			}
			if r.RunDir != "" {
				if _, err := runner.ReadResult(r.RunDir); err == nil {
					continue
				}
			}
		}
		if id, ok := first[work]; ok {
			earlier[id]++
			continue
		}
		first[work] = r.ID
		out = append(out, r)
	}
	return out, earlier, nil
}

// clip bounds one free-text field, by characters and never through one.
func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= boardJSONText {
		return s
	}
	if r := []rune(s); len(r) > boardJSONText {
		return fmt.Sprintf("%s…", string(r[:boardJSONText-1]))
	}
	return s
}

// timeOrNil turns the zero time into null: a thread nobody wrote in has no last
// message, not one from the year 1.
func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() || t.Unix() == 0 {
		return nil
	}
	return &t
}
