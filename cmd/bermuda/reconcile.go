package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr"
	"github.com/bon5co/bermuda/v3/internal/runner"
	"github.com/bon5co/bermuda/v3/internal/statefs"
	"github.com/bon5co/bermuda/v3/internal/store"
)

// reconcileRuns resolves runs the store still believes are in flight.
//
// A run's outcome is recorded by the process that launched it, so anything that
// kills that process — a crash, an OOM, or a job that stops the scheduler —
// leaves the row stuck at "running" even though the work finished. That is not
// hypothetical: a scheduled job was told to stop the daemon to observe the
// board's unhealthy state, and killed the very process supervising its own run.
//
// The fix is to take the outcome from where it actually lives. result.json is
// written by the agent and outlives every process involved, so a stuck row can
// always be resolved after the fact:
//
//   - result.json readable  -> adopt its verdict, done or failed
//   - no result, agent gone -> park it as orphaned for a human
//   - no result, agent live -> genuinely still running; leave it alone
//
// Under the hc backend (S4.5, R1, R5) the same three outcomes hold, with two
// additions. A run whose ids belong to the other backend is left exactly as it
// is — not resolved, not parked, and not adopted from its result.json either,
// because a backend that cannot see a run cannot know the file is the whole
// story. And a run whose terminal has finished without a result is ended as
// done, found through run.TabID (hc:tN) and, failing that, the bermuda.agent
// label: a finished terminal is not a missing one, and calling it orphaned would
// park work that ended on its own. One that was ended from outside is parked like
// a missing one (R21).
//
// A run it settles as done from its result file may still have its terminal up:
// the supervisor that would have closed it is the process that died. Reconcile
// closes it in its place (R22), after every row is settled, so that a core slow
// to end a program delays no other run's outcome.
//
// The same argument applies one state later, to runs already filed as parked
// for want of a result: see reconcileParked.
func reconcileRuns(ctx context.Context, s *store.Store, h herdr.Backend) (int, error) {
	runs, err := s.Runs(ctx, "running", 200)
	if err != nil {
		return 0, err
	}

	fixed := 0
	var finished []store.Run
	for _, r := range runs {
		if runForeign(h, r) {
			continue
		}
		resolved, ok := resolveRun(ctx, r, h)
		if !ok {
			continue
		}
		if err := s.PutRun(ctx, resolved); err != nil {
			return fixed, err
		}
		fixed++
		if resolved.Outcome == "done" {
			finished = append(finished, resolved)
		}
	}

	n, err := reconcileParkedFor(ctx, s, h)
	for _, r := range finished {
		fbCloseLeftover(ctx, s, h, r)
	}
	return fixed + n, err
}

// fbPersistentAgent is how the runner names a persistent job's agent; every other
// agent's name starts with "bm-".
const fbPersistentAgent = "bmp-"

// fbCloseLeftover ends the terminal of a run reconcile just settled as done, when
// it is still live (R22). It is the end of the runner's own path, reached by a run
// whose supervisor did not live to walk it: archive the screen, then close.
//
// Everything that has to hold for the runner to close a terminal has to be known
// to hold here:
//
//   - the run is this hc backend's and names its terminal;
//   - its job is on record and not persistent, and its agent does not carry a
//     persistent agent's name (the job may have been edited since). A job that
//     cannot be read might be persistent, so its terminal is left alone;
//   - the terminal is live and carries this run's own bermuda.run label. Closing
//     checks ownership once more (S3.10).
//
// Only runs that were still "running" get here. A parked run corrected from disk
// by reconcileParked keeps its terminal: a person was told to look at it.
//
// Best effort. The row is already right, and a terminal that will not go is one
// line on stderr.
func fbCloseLeftover(ctx context.Context, s *store.Store, h herdr.Backend, r store.Run) {
	f, ok := h.(runTerminalFinder)
	if !ok || h.Name() != herdr.NameHC || !herdr.IsHCID(r.TabID) || strings.HasPrefix(r.AgentName, fbPersistentAgent) {
		return
	}
	job, err := s.Job(ctx, r.JobID)
	if err != nil || job.Persistent {
		return
	}
	t, found, err := f.SpcRunTerminal(ctx, r.TabID, r.ID, r.AgentName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bermuda: run %s is done, but its terminal could not be looked up: %v\n", r.ID, err)
		return
	}
	if !found || !t.Live() || t.Label(herdr.LabelRun) != r.ID {
		return
	}
	// The screen is the only copy of what the agent said, and closing destroys it.
	// Never over one the runner already took.
	path := filepath.Join(r.RunDir, "transcript.txt")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		if text, err := h.AgentRead(ctx, t.ID()); err == nil {
			_ = os.WriteFile(path, []byte(text), statefs.File)
		}
	}
	if err := h.TabClose(ctx, t.ID()); err != nil {
		fmt.Fprintf(os.Stderr, "bermuda: run %s is done, but its terminal %s is still open: %v\n", r.ID, t.ID(), err)
	}
}

// runForeign reports whether a run belongs to the other backend: its tab or its
// space carries an id this backend did not hand out (S1.5, R1). A run with no
// ids at all is nobody's in particular and is handled as it always was.
// Without a backend there is nobody to be foreign to.
func runForeign(h herdr.Backend, r store.Run) bool {
	if h == nil {
		return false
	}
	name := h.Name()
	return !herdr.Owns(name, r.TabID) || !herdr.Owns(name, r.Space)
}

// runTerminalFinder is what an hc backend offers reconcile beyond the Backend
// interface: the terminal itself, so a finished one can be told from a missing
// one. AgentGet cannot: both a finished terminal and an agent whose turn is done
// read as StatusDone.
type runTerminalFinder interface {
	SpcRunTerminal(ctx context.Context, tabID, runID, agentName string) (herdr.Terminal, bool, error)
}

// reconcileParked is reconcileParkedFor the backend this process talks to. The
// daemon's periodic pass calls it without one.
func reconcileParked(ctx context.Context, s *store.Store) (int, error) {
	return reconcileParkedFor(ctx, s, hrdBackend())
}

// reconcileParked re-reads the runs that were parked for want of a result.
//
// A park is a verdict about a moment: nothing was on disk when the process
// supervising the run looked. The agent outlives that process and keeps
// writing, so the verdict can be wrong by the time anyone reads it — one run
// was filed as "parked (no_result)" thirty seconds in while its agent went on
// working for another ten minutes and then wrote result.json. The file is the
// authority, so a park that the disk contradicts is corrected here rather than
// standing forever.
//
// Only parks that mean "no result was seen" are revisited. A park that means a
// human is needed — blocked — is left alone: the file appearing later does not
// undo the question the agent asked.
func reconcileParkedFor(ctx context.Context, s *store.Store, h herdr.Backend) (int, error) {
	runs, err := s.Runs(ctx, "parked", 200)
	if err != nil {
		return 0, err
	}
	fixed := 0
	for _, r := range runs {
		if runForeign(h, r) {
			continue
		}
		switch r.ParkReason {
		case "no_result", string(runner.ParkAgentLost), "timeout", "orphaned":
		default:
			continue
		}
		changed, err := reconcileOneParked(ctx, s, r)
		if err != nil {
			return fixed, err
		}
		if changed {
			fixed++
		}
	}
	return fixed, nil
}

// reconcileOneParked corrects a single parked run from what is on disk.
//
// A flow run is judged by its steps, since that is where its results live:
// each step directory is re-read, any step the disk says succeeded is corrected,
// and the run itself only becomes done when every declared step has. A run
// parked with a step still genuinely unfinished stays parked — the steps after
// it never ran, and calling that done would be the same wrong answer in the
// other direction.
func reconcileOneParked(ctx context.Context, s *store.Store, r store.Run) (bool, error) {
	dir := r.RunDir
	if dir == "" {
		dir = runDirFor(r.ID)
	}

	steps, err := s.RunSteps(ctx, r.ID)
	if err != nil {
		return false, err
	}
	if len(steps) == 0 {
		res, err := runner.ReadResult(dir)
		if err != nil {
			return false, nil
		}
		r.RunDir = dir
		r.Outcome = "done"
		if res.Status != "ok" {
			r.Outcome = "failed"
		}
		r.ParkReason = ""
		if res.Note != "" {
			r.Note = res.Note
		}
		r.EndedAt = endedAt(dir)
		return true, s.PutRun(ctx, r)
	}

	changed := false
	done, latest := 0, time.Time{}
	for _, st := range steps {
		stepDir := st.StepDir
		if stepDir == "" {
			stepDir = runner.StepDir(dir, st.StepID)
		}
		res, readErr := runner.ReadResult(stepDir)
		ok := readErr == nil && res.Status == "ok"
		if ok {
			done++
			if end := endedAt(stepDir); end != nil && end.After(latest) {
				latest = *end
			}
		}
		if !ok || st.Outcome == store.StepDone {
			continue
		}
		// The disk says this step finished and the row says it did not. The row
		// is the one that was written by a process guessing.
		st.Outcome, st.ParkReason, st.StepDir = store.StepDone, "", stepDir
		if res.Note != "" {
			st.Note = res.Note
		}
		st.EndedAt = endedAt(stepDir)
		if err := s.PutRunStep(ctx, st); err != nil {
			return changed, err
		}
		changed = true
	}

	if done < len(steps) {
		return changed, nil
	}
	r.RunDir = dir
	r.Outcome, r.ParkReason = "done", ""
	r.Note = fmt.Sprintf("%d/%d steps ok", done, len(steps))
	if !latest.IsZero() {
		r.EndedAt = &latest
	}
	return true, s.PutRun(ctx, r)
}

// resolveRun decides what a stuck run really was, or reports that it is still
// legitimately in flight.
func resolveRun(ctx context.Context, r store.Run, h herdr.Backend) (store.Run, bool) {
	// Rows written before the run directory was recorded up front carry an
	// empty one, so fall back to where the runner always puts it.
	dir := r.RunDir
	if dir == "" {
		dir = runDirFor(r.ID)
	}
	if dir != "" {
		if res, err := runner.ReadResult(dir); err == nil {
			r.RunDir = dir
			r.Outcome = "done"
			if res.Status != "ok" {
				r.Outcome = "failed"
			}
			if res.Note != "" {
				r.Note = res.Note
			}
			// The result file's timestamp is when the work actually ended,
			// which is closer to the truth than the moment anyone noticed.
			r.EndedAt = endedAt(dir)
			return r, true
		}
	}

	// No result. If the agent is gone the run cannot finish, and cannot be
	// judged either — park it rather than guessing or silently rerunning.
	if h == nil {
		return r, false
	}
	if f, ok := h.(runTerminalFinder); ok && h.Name() == herdr.NameHC {
		return resolveHCRun(ctx, r, f)
	}
	if r.AgentName == "" {
		return r, false
	}
	if _, err := h.AgentGet(ctx, r.AgentName); err != nil {
		now := time.Now()
		r.Outcome, r.ParkReason, r.EndedAt = "parked", "orphaned", &now
		return r, true
	}
	return r, false
}

// resolveHCRun is resolveRun's last step for a run of the hc backend, once no
// result file settled it (S4.5, R5).
//
//   - terminal gone        -> parked as orphaned, as on the TUI
//   - terminal finished    -> done when its program exited by itself, which is
//     not the same as being lost; parked as orphaned when something else ended
//     it (killed, a host shutdown, a lost holder, a restart, a signal) or it
//     failed, since neither is a run that finished (R21, R27)
//   - terminal live        -> still running; left alone
//   - hc cannot be asked   -> left alone: not knowing is not "gone", and parking
//     every run because the core was restarting would be worse than the stuck
//     row it replaces
func resolveHCRun(ctx context.Context, r store.Run, f runTerminalFinder) (store.Run, bool) {
	if r.AgentName == "" && r.TabID == "" {
		return r, false
	}
	t, found, err := f.SpcRunTerminal(ctx, r.TabID, r.ID, r.AgentName)
	if err != nil {
		return r, false
	}
	now := time.Now()
	switch {
	case !found:
		r.Outcome, r.ParkReason, r.EndedAt = "parked", "orphaned", &now
	case !t.Live() && fdCutShort(t) != "":
		r.Outcome, r.ParkReason, r.EndedAt = "parked", "orphaned", &now
		if r.Note == "" {
			r.Note = fdCutShort(t) + " without writing a result file"
		}
	case !t.Live():
		r.Outcome, r.ParkReason, r.EndedAt = "done", "", &now
		if r.Note == "" {
			r.Note = "agent terminal finished without writing a result file"
		}
	default:
		return r, false
	}
	return r, true
}

// fdCutShort says what kept a finished terminal's program from ending by itself,
// "" when nothing did (R21, R27).
//
// hc names what ended a program; a terminal that does not say is one from before
// it did, and counts as having exited. "exited" alone is not the whole answer: hc
// gives it as well for a program a signal ended (kill -9, or the system short of
// memory), with the signal beside it, and for one that failed, with its exit code.
// Neither did its work, and calling it done would hide that from everybody. An exit
// code hc does not know says nothing.
func fdCutShort(t herdr.Terminal) string {
	switch {
	case t.Reason != "" && t.Reason != "exited":
		return fmt.Sprintf("agent terminal was ended from outside (%s)", t.Reason)
	case t.Signal != nil:
		return fmt.Sprintf("agent program was ended by signal %d", *t.Signal)
	case t.ExitCode != nil && *t.ExitCode != 0:
		return fmt.Sprintf("agent program exited with code %d", *t.ExitCode)
	}
	return ""
}

// runDirFor is where a run's artifacts live, derived the same way the runner
// derives it.
func runDirFor(runID string) string {
	return filepath.Join(stateDir(), "runs", runID)
}

// endedAt is when the result file was written, falling back to now.
func endedAt(runDir string) *time.Time {
	if fi, err := os.Stat(filepath.Join(runDir, "result.json")); err == nil {
		t := fi.ModTime()
		return &t
	}
	t := time.Now()
	return &t
}

// reconcileOnStart resolves stuck runs as the daemon comes up.
//
// The sentinel restarts a dead daemon within seconds, so this is the first thing
// to run after the death that stranded a row — without it, a stuck run waits for
// the next Herdr restart to be noticed.
func reconcileOnStart(s *store.Store) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	n, err := reconcileRuns(ctx, s, hrdBackend())
	if err != nil {
		fmt.Fprintln(os.Stderr, "bermuda: reconcile:", err)
		return
	}
	if n > 0 {
		fmt.Printf("bermuda: resolved %d run(s) left in flight by a previous process\n", n)
	}
}
