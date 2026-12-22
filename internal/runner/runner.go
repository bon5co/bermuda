// Package runner executes one job as an interactive herdr agent.
//
// The lifecycle proven by the spike:
//
//  1. ensure a dedicated bermuda workspace exists (never touch the user's own)
//  2. create a tab in it, injecting BERMUDA_RUN_DIR into the shell env
//  3. start an interactive agent in that tab's pane
//  4. submit the prompt and wait for the agent to settle
//  5. read result.json from the run dir — the sole authority on outcome
//  6. close the tab on success, keep it open when parked so a human can attend
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
	"github.com/bon5co/bermuda/v4/internal/statefs"
)

// WorkspaceLabel is the dedicated workspace bermuda owns. Runs only ever
// create, inspect, and close tabs inside it.
//
// Capitalised because Herdr prints it in the sidebar beside spaces people named
// themselves, and matched with IsWorkspaceLabel rather than by equality: a
// workspace called "bermuda" from an earlier version is the same workspace, and
// an exact match would quietly build a second one beside it and put the runs
// there.
const WorkspaceLabel = "Bermuda"

// IsWorkspaceLabel reports whether a workspace is the one bermuda owns.
func IsWorkspaceLabel(label string) bool {
	return strings.EqualFold(label, WorkspaceLabel)
}

// PluginSource identifies bermuda to Herdr for pane metadata and the agent
// view. Herdr scopes both by source, so this must match the plugin id.
const PluginSource = "bon5co.bermuda"

// TokenJob is the metadata token every bermuda pane carries. The agent view
// selects on its presence, so it is what makes a pane bermuda's.
const TokenJob = "bermuda_job"

// Outcome is the terminal state of a run.
type Outcome string

const (
	// OutcomeDone means result.json was written and reported success.
	OutcomeDone Outcome = "done"
	// OutcomeFailed means the agent finished but reported failure.
	OutcomeFailed Outcome = "failed"
	// OutcomeParked means the run needs a human: the agent blocked, the wait
	// timed out, or it exited without writing result.json. The tab is left
	// open in every parked case.
	OutcomeParked Outcome = "parked"
)

// ParkReason explains why a run parked.
type ParkReason string

const (
	ParkBlocked   ParkReason = "blocked"    // agent waiting on human input
	ParkTimeout   ParkReason = "timeout"    // exceeded the job's deadline
	ParkNoResult  ParkReason = "no_result"  // agent ended without result.json
	ParkBadResult ParkReason = "bad_result" // result.json present but unparseable
	// ParkAgentLost means bermuda stopped being able to observe the agent —
	// herdr reported it gone, or the control call failed — and no result.json
	// had appeared by the job's deadline. It is deliberately not no_result:
	// "the agent ended without writing" is a claim about the agent, and losing
	// sight of a process is not evidence that it stopped.
	ParkAgentLost ParkReason = "agent_lost"
)

// Job is one unit of scheduled work.
type Job struct {
	// ID is the stable job identifier, used to name agents and run dirs.
	ID string
	// Prompt is the instruction sent to the agent. ResultContract is appended
	// to it automatically.
	Prompt string
	// CWD is the working directory the agent starts in.
	CWD string
	// Kind is the herdr agent kind ("claude", "codex", ...).
	Kind string
	// AgentArgs are passed to the agent binary, e.g. permission flags.
	AgentArgs []string
	// Timeout bounds the prompt wait. Zero means wait indefinitely.
	Timeout time.Duration
	// Env is injected into the agent's shell alongside BERMUDA_RUN_DIR.
	Env map[string]string
	// WorkspaceID puts this run's tab in a named space instead of the one
	// bermuda owns. A flow sets it so every step of one run lands in the same
	// space and therefore in the same thread; a space is a membership list, and
	// steps that share one can read each other's findings.
	//
	// A space that has gone is not a reason to refuse the run: the tab falls back
	// to bermuda's own space, which is where it would have gone before this
	// existed.
	WorkspaceID string
	// Persistent keeps this job's agent alive between runs and reuses it,
	// skipping tab creation and agent startup. The agent's context is cleared
	// before each run, so runs stay independent: reuse is about avoiding
	// startup cost, not about carrying a conversation forward.
	Persistent bool
	// KeepContext leaves a reused agent's conversation in place instead of
	// clearing it, so consecutive runs of one job are one continuous
	// conversation. Only meaningful with Persistent, which is what supplies
	// the agent to reuse.
	//
	// The cost is that the conversation grows every run and is replayed every
	// run. Auto-compact is the bound; a job that keeps context without one
	// ends up spending its window on its own history.
	KeepContext bool
	// feAgain marks a flow step that has been started before, so that a terminal its
	// earlier attempt left under hc is ended before this one is launched (R35).
	feAgain bool
}

// persistentAgentName is the stable agent name for a persistent job. It does
// not vary per run, which is what makes the agent findable next time.
func persistentAgentName(jobID string) string {
	name := sanitizeAgentName("bmp-" + jobID)
	if len(name) > 32 {
		// herdr refuses a name longer than 32 characters outright
		// (invalid_agent_name), so an unbounded name means every run of a
		// persistent job fails to start — nothing about the job says why.
		//
		// The head is kept rather than the tail, because a persistent name has
		// no run id to make its tail distinctive and the readable part of a job
		// id is at the front. A digest of the whole id is appended so two long
		// ids sharing a prefix are not handed the same agent, which would let
		// one job inherit another's conversation.
		sum := fnv.New32a()
		_, _ = sum.Write([]byte(jobID))
		head := strings.TrimRight(name[:23], "-_")
		name = head + "-" + strconv.FormatUint(uint64(sum.Sum32()), 36)
	}
	return name
}

// Result is what a job writes to result.json.
type Result struct {
	Status string          `json:"status"` // "ok" or "error"
	Note   string          `json:"note"`
	Data   json.RawMessage `json:"data,omitempty"`
}

// Run is the record of a single execution.
type Run struct {
	JobID      string
	RunID      string
	RunDir     string
	Outcome    Outcome
	ParkReason ParkReason
	Status     herdrcli.AgentStatus
	Result     *Result
	AgentName  string
	TabID      string
	PaneID     string
	StartedAt  time.Time
	EndedAt    time.Time
	Err        error
	// MetaErr records a failure to label the pane. It is cosmetic and never
	// changes the run's outcome.
	MetaErr error
	// fcNote is what bermuda saw of a park that has more to say than its reason
	// does: the agent that never reported a status (R24). "" for every other run.
	fcNote string
	// transcript is the archived screen text, kept only long enough for
	// recordPark to look for a usage-limit refusal in it. It never reaches the
	// outcome: see usageLimitLine.
	transcript string
}

// fail records an error bermuda itself observed and returns it unchanged.
//
// The error was already returned to the caller; what was missing is that it
// never reached the run. A run that dies on the launch path — no workspace, no
// tab, an agent that would not start — writes no result.json, so the run row
// persisted for it carried an empty note and the failure explained itself
// nowhere. Twelve of the fleet's ninety-eight failures classify as `unknown`
// for exactly that reason (2026-08-17, Failure Causes on the Fleet): the words
// existed, on a process that had already exited by the time anybody asked.
//
// The first error wins. Later cleanup — a tab that would not close after the
// agent failed to start — describes the aftermath, not the cause.
func (r *Run) fail(err error) error {
	if r.Err == nil {
		r.Err = err
		r.writeErrFile()
	}
	return err
}

// ErrFile is where a run records what bermuda itself observed going wrong.
//
// The run row in the database is not the only reader. Every instrument that
// asks why the fleet failed — fleet-inventory, failure-cause, the freshness
// watchman — walks the run directories, because a directory outlives the
// database it was indexed in and is what a person finds first. Those tools see
// a launch failure as a directory holding a prompt and nothing else, and a
// failure that left no words classifies as `unknown`, which is a gap in the
// rules rather than a fact about the run.
//
// It is deliberately not result.json. That file is the agent's own account of
// the work and the sole authority on the outcome; writing one on the agent's
// behalf would forge the one signal the runner trusts. This file makes the
// harness's account separately readable, and a reader that wants the agent's
// answer still finds nothing — which is the truth.
const ErrFile = "bermuda-error.txt"

// writeErrFile records the error beside the run's other artifacts.
//
// Best-effort and silent: the run has already failed, and failing to write a
// note about a failure must not become a second failure. There is nothing to
// write into when the run directory is what could not be created.
func (r *Run) writeErrFile() {
	if r.RunDir == "" || r.Err == nil {
		return
	}
	_ = os.WriteFile(filepath.Join(r.RunDir, ErrFile), []byte(r.Err.Error()+"\n"), statefs.File)
}

// parkNote is what bermuda observed about a park, in its own words.
//
// Only the parks bermuda actually watched happen get one. `no_result` does not:
// what bermuda saw was an agent ending and no file appearing, which is the
// absence the reason already names, and prose restating it would put words in
// the mouth of a run that observed nothing. `bad_result` does not either — the
// file is there, it is the agent's own account, and its unreadability is
// visible to any reader that opens it.
func parkNote(reason ParkReason) string {
	switch reason {
	case ParkBlocked:
		return "the agent blocked waiting on human input; no result.json was written"
	case ParkTimeout:
		return "the agent did not finish within the job's timeout"
	case ParkAgentLost:
		return "bermuda lost sight of the agent and no result.json appeared before the deadline"
	}
	return ""
}

// usageLimitBanner matches the agent's refusal when the account is out of
// quota, in the whitespace-collapsed transcript. The banner is rendered inside
// the TUI at whatever width the pane happened to be, so it wraps in a different
// place every time and can only be matched after normalising.
// The reset time is bounded by the "/upgrade" that always follows it rather
// than by "not a slash": the time carries a zone and "resets 2pm (Asia/Tokyo)"
// has a slash of its own.
var usageLimitBanner = regexp.MustCompile(`hit your (\w+) limit(?:\s*·\s*resets\s+(.{0,40}?)\s*/upgrade)?`)

// loginExpiredBanner matches the other refusal that is about the account and
// not the job: the agent starts, finds no valid credential, and prints
// "Login expired · Please run /login" instead of reading its prompt. Same
// normalisation as above, because it wraps the same way.
//
// On 2026-09-01 rt-template-daily parked on this with an empty note and the
// self-heal scan listed it as a broken job to diagnose, which is exactly the
// waste the quota banner above was added to stop. A refusal is a refusal
// whichever wall it hit.
var loginExpiredBanner = regexp.MustCompile(`Login expired\s*·?\s*Please run /login`)

// collapseSpace rewrites every run of whitespace as one space, so a banner
// broken across four wrapped lines reads as the one sentence it is.
func collapseSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

// usageLimitLine reports the account wall an agent refused on, or "" -- the
// exhausted quota, or a login that had expired before the prompt was read.
//
// This is the one thing the transcript is read for, and it deliberately feeds
// the harness's own note and nothing else. The outcome stays where it belongs:
// result.json is the sole authority, and a run that hit a limit really did end
// without writing one, so it is really a `no_result` park. What was missing is
// only that the reason existed nowhere a reader could find it.
//
// The incident: on 2026-08-29 the weekly limit was exhausted and every
// scheduled run between 00:00 and 13:34 JST parked with an empty note — eight
// runs across seven jobs, four of which the self-heal job then listed as broken
// jobs to diagnose. Nothing was wrong with any of them, and the only copy of
// that fact was one line of screen text inside each run directory.
func usageLimitLine(transcript string) string {
	flat := collapseSpace(transcript)
	m := usageLimitBanner.FindStringSubmatch(flat)
	if m == nil {
		// The other account wall. Named as a thing the account has rather than
		// a limit it hit, so the sentences built from this read the same way:
		// "refused on a Claude login that had expired".
		if loginExpiredBanner.MatchString(flat) {
			return "login that had expired"
		}
		return ""
	}
	line := m[1] + " limit"
	if m[2] != "" {
		line += ", resets " + strings.TrimSpace(m[2])
	}
	return line
}

// recordPark leaves an observed park's reason where the instruments read.
//
// The run row has a ParkReason column and needs no prose; a run *directory* has
// no columns at all. Every instrument that asks why the fleet failed —
// fleet-inventory, failure-cause, the freshness watchman — walks the
// directories, because a directory outlives the database that indexed it. A
// blocked run leaves them a prompt and nothing else, and a failure that left no
// words classifies as `unknown`: two runs of this fleet's own night shift
// parked on an interactive menu in a headless session on 2026-08-26 and said so
// nowhere a reader could find.
//
// An error already recorded wins. `fail` describes a launch that died, which is
// a more specific fact than the park that followed it. Best-effort and silent,
// for the same reason as writeErrFile: the run has already stopped, and failing
// to write a note about it must not become a second failure.
func (r *Run) recordPark() {
	if r.RunDir == "" || r.Err != nil || r.Outcome != OutcomeParked {
		return
	}
	note := parkNote(r.ParkReason)
	if r.fcNote != "" {
		note = r.fcNote
	}
	if limit := r.quotaRefusal(); limit != "" {
		// An agent that refused on quota attempted no work at all, which is a
		// different fact about the job than "it ran and wrote nothing" — and
		// the one every reader of this park wants first.
		note = "the agent refused the prompt on a Claude " + limit +
			"; no work was attempted and the job itself is not implicated"
	}
	if note == "" {
		return
	}
	_ = os.WriteFile(filepath.Join(r.RunDir, ErrFile), []byte(note+"\n"), statefs.File)
}

// Note is what this run says about itself on the row that outlives it.
//
// result.json wins whenever the agent wrote one: it is the agent's own account
// of the work, and the runner trusts no other channel for the outcome. When
// there is none, the run says what bermuda observed instead, prefixed so the
// two are never confused downstream — an agent's note is a claim about the
// work, a bermuda note is a claim about the launch, and only one of them is
// evidence of a defect in the job.
//
// A park with no error stays silent on purpose. "The agent ended without
// writing result.json" is already the ParkReason, stored in its own column, and
// restating it as prose would put words in the mouth of a run that observed
// nothing.
func (r *Run) Note() string {
	if r.Result != nil {
		return r.Result.Note
	}
	if r.Err != nil {
		return "bermuda: " + r.Err.Error()
	}
	if r.fcNote != "" {
		return "bermuda: " + r.fcNote
	}
	if limit := r.quotaRefusal(); limit != "" {
		// The exception to the silence below, and the reason it is one: this is
		// not a restatement of the ParkReason but a different fact — the agent
		// never got as far as the job. Without it the row reads exactly like a
		// job that ran and failed, and anything reading rows (the board, the
		// self-heal scan) sends a reader to diagnose a job that is fine.
		return "bermuda: agent refused on a Claude " + limit + "; no work attempted"
	}
	return ""
}

// quotaRefusal reports the account limit this run refused on, or "".
//
// Only a `no_result` park qualifies, however loudly the screen shows a banner.
// "No work was attempted" is a claim, and it is only true for the park whose
// whole content is that the agent ended and wrote nothing. A run that blocked,
// timed out, or was lost did something bermuda watched, and a transcript
// scrolled back to an earlier refusal — the quota cleared, the agent ran on,
// the run timed out an hour later — would have that claim contradict the very
// ParkReason beside it.
func (r *Run) quotaRefusal() string {
	if r.Outcome != OutcomeParked || r.ParkReason != ParkNoResult {
		return ""
	}
	return usageLimitLine(r.transcript)
}

// Runner executes jobs against a herdr server.
type Runner struct {
	// Herdr is whichever backend this process selected (herdr.Select). The TUI
	// client satisfies it, so a bare *herdrcli.Client can still be assigned.
	Herdr herdr.Backend
	// StateDir holds per-run directories. It is bermuda's own state directory,
	// not herdr's: the command layer resolves it and deliberately ignores
	// HERDR_PLUGIN_STATE_DIR, because the scheduler runs with no herdr server
	// at all and a plugin pane must not end up on a second database.
	StateDir string
	// StartTimeout bounds waiting for the agent to become interactive: the launch,
	// and under hc the wait for the agent's first status before anything is typed
	// into it (R24). Zero means the default.
	StartTimeout time.Duration
	// ResultPoll is how often a lost agent's run directory is re-checked for
	// result.json. Zero means the default.
	ResultPoll time.Duration
	// ResultGrace bounds that wait for a job that declared no timeout of its
	// own. A job with a timeout is bounded by its timeout instead. Zero means
	// the default.
	ResultGrace time.Duration
	// OnLaunch, when set, is called once the run has an agent: right after the
	// backend's Launch returned (or, for a persistent job, once the live agent
	// it will reuse was found), before the first prompt is sent. run.TabID,
	// run.PaneID and run.AgentName are set. The caller persists them there, so a
	// supervisor that dies while the agent is still working leaves a row that
	// says where the agent is (R10); without it those fields are only written
	// when the run finishes, which is the one moment a killed supervisor never
	// reaches. It must not fail the run: it returns nothing.
	OnLaunch func(ctx context.Context, run *Run)
}

const (
	defaultResultPoll  = 2 * time.Second
	defaultResultGrace = 15 * time.Minute
	// fcDefaultStartTimeout is StartTimeout when none is set.
	fcDefaultStartTimeout = 60 * time.Second
)

// resultContract is appended to every prompt. The result file is the only
// channel the runner trusts, so the contract has to be stated on every run.
// The contract names the file-writing tool deliberately. Left to itself an
// agent reaches for a shell redirect, which needs Bash permission and parks
// every run on a permission prompt; a plain file write is covered by
// acceptEdits, so unattended jobs need no permission bypass.
// It lives in prompt.md alongside the job's own instructions, so its length
// and line breaks are unconstrained.
const resultContract = `

---
When finished, use your file-writing tool (not a shell command or redirect) to write %s with this exact shape: {"status":"ok"|"error","note":"<one line summary>"}. Write that file even if the task failed; it is the only signal that this run completed.`

// Execute runs one job to completion and returns its record.
//
// A non-nil Run is returned even on failure so callers can persist and park
// partial runs; check Run.Outcome, not the error, to decide what happened.
func (r *Runner) Execute(ctx context.Context, job Job, runID string) (*Run, error) {
	return r.ExecuteIn(ctx, job, runID, filepath.Join(r.StateDir, "runs", runID))
}

// ExecuteIn runs one job with its artifacts in a caller-chosen directory.
//
// Flow steps use it: a step is a run in every respect except where its
// result.json lives, which is inside the flow's run directory rather than
// beside it. Everything else — the result contract, the parking rules, the
// transcript — is the same, so a step needs no result plumbing of its own.
func (r *Runner) ExecuteIn(ctx context.Context, job Job, runID, runDir string) (*Run, error) {
	run := &Run{
		JobID:     job.ID,
		RunID:     runID,
		AgentName: agentName(job.ID, runID),
		StartedAt: time.Now(),
	}
	// Every early return still needs a usable duration and outcome.
	run.Outcome = OutcomeParked
	run.ParkReason = ParkNoResult
	defer func() {
		if run.EndedAt.IsZero() {
			run.EndedAt = time.Now()
		}
	}()

	if err := os.MkdirAll(runDir, statefs.Dir); err != nil {
		return run, run.fail(fmt.Errorf("create run dir: %w", err))
	}
	run.RunDir = runDir

	if job.Persistent {
		run.AgentName = persistentAgentName(job.ID)
		// Reuse the live agent when it is still there and free. A blocked
		// agent is deliberately not reused: it is waiting on a human, and
		// prompting it would answer its question with the next job prompt.
		ag, err := r.fcFindPersistent(ctx, run.AgentName)
		if err != nil && fcOnHC(r.Herdr) && !herdrcli.Code(err, herdr.CodeAgentGone) {
			// Nobody knows whether the agent is there, which is not the same as its
			// being gone: a launch now would fail on its name if it is.
			return run, run.fail(fmt.Errorf("look up agent: %w", err))
		}
		if err == nil && fxHCFinished(ag) {
			// R6 (S3.2, S3.6): the agent's terminal under hc has finished, so there
			// is nothing to reuse and nothing to /clear. Remove what is left of it
			// and fall through to a fresh launch under the same name.
			if err := r.fxDropFinished(ctx, ag); err != nil {
				return run, run.fail(err)
			}
		} else if err == nil {
			switch ag.AgentStatus {
			case herdrcli.StatusBlocked:
				run.Outcome, run.ParkReason = OutcomeParked, ParkBlocked
				run.TabID, run.PaneID, run.Status = ag.TabID, ag.PaneID, ag.AgentStatus
				run.EndedAt = time.Now()
				run.recordPark()
				return run, nil
			default:
				run.TabID, run.PaneID = ag.TabID, ag.PaneID
				r.fxLaunched(ctx, run)
				// A job that keeps context is deliberately not cleared: its
				// whole point is that this run can see what the last one did.
				if job.KeepContext {
					return r.promptAndClassify(ctx, run, job, runDir)
				}
				// /clear is the first thing this run types, so it is what waits for
				// an agent that has not reported a status (R24).
				submit, err := r.fcAwaitStart(ctx, run.AgentName)
				if err != nil {
					return r.fcFinishUnprompted(ctx, run, job, runDir, err)
				}
				if err := r.clearAgent(ctx, run.AgentName, submit); err != nil {
					if status, refused := faRefusedPrompt(err); refused {
						// The agent went to a dialog, or ended, since it was looked
						// at. Prompting it uncleared is no way on from there.
						return r.faFinish(ctx, run, job, runDir, status, nil)
					}
					return run, run.fail(fmt.Errorf("clear agent: %w", err))
				}
				return r.fcPromptAndClassify(ctx, run, job, runDir, r.fcSubmitTo(run.AgentName))
			}
		}
	}

	spaceID, err := r.spaceFor(ctx, job)
	if err != nil {
		return run, run.fail(fmt.Errorf("ensure bermuda's space: %w", err))
	}
	if job.feAgain {
		if err := r.feEndEarlier(ctx, runID, run.AgentName); err != nil {
			return run, run.fail(err)
		}
	}

	env := map[string]string{"BERMUDA_RUN_DIR": runDir, "BERMUDA_JOB_ID": job.ID}
	for k, v := range job.Env {
		env[k] = v
	}

	job.AgentArgs = withRunDirAccess(job.Kind, job.AgentArgs, runDir)
	// One call opens the tab and starts the agent in it: how the backend gets
	// there (a tab, a shell prompt, an agent start; or one headless terminal) is
	// its own business. A Launched comes back whenever a tab exists, including
	// when the start then failed, and the error already says which stage failed.
	launched, err := r.Herdr.Launch(ctx, herdr.LaunchSpec{
		WorkspaceID: spaceID,
		TabLabel:    job.ID,
		CWD:         job.CWD,
		Env:         env,
		AgentName:   run.AgentName,
		Kind:        job.Kind,
		AgentArgs:   job.AgentArgs,
		RunID:       runID,
		JobID:       job.ID,
		V4StateDir:  r.StateDir,
		Timeout:     r.fcStartTimeout(),
	})
	if launched != nil {
		run.TabID, run.PaneID = launched.TabID, launched.PaneID
	}
	if err != nil {
		if launched != nil {
			// The agent never ran, so there is nothing here for a human to attend
			// to. Reclaim the tab rather than leaking one per failed start.
			closeCtx, cancel := faCloseContext(ctx, run.TabID)
			if closeErr := r.Herdr.TabClose(closeCtx, run.TabID); closeErr == nil {
				run.TabID = ""
			}
			cancel()
		}
		return run, run.fail(err)
	}
	r.fxLaunched(ctx, run)

	return r.promptAndClassify(ctx, run, job, runDir)
}

// fxLaunched hands the run to OnLaunch (R10), if there is one.
func (r *Runner) fxLaunched(ctx context.Context, run *Run) {
	if r.OnLaunch != nil && run.TabID != "" {
		r.OnLaunch(ctx, run)
	}
}

// fxHCFinished reports whether a persistent agent's terminal under the hc
// backend has finished (R6). AgentGet maps a finished terminal to StatusDone,
// and so it does a live terminal whose agent reports state "done"; only the
// first is gone. InteractiveReady is what tells them apart: the hc backend sets
// it for a live terminal that reports a status, so a done agent that is not
// interactive-ready is a terminal that is no longer live. A live one that is done
// is reused like any idle one, with its conversation (KeepContext) intact. The
// TUI backend never produces an hc: id, so its behaviour is not touched.
func fxHCFinished(ag *herdrcli.Agent) bool {
	return ag != nil && ag.AgentStatus == herdrcli.StatusDone &&
		herdr.IsHCID(ag.PaneID) && !ag.InteractiveReady
}

// fxDropFinished removes a finished persistent terminal so that a fresh one can
// be launched under its name (R6). The backend only removes a terminal bermuda
// started (S3.10); one it did not start is left alone, and the launch goes ahead
// anyway, because hc names are unique among live terminals only and a finished
// one holds nothing.
func (r *Runner) fxDropFinished(ctx context.Context, ag *herdrcli.Agent) error {
	id := ag.TabID
	if id == "" {
		id = ag.PaneID
	}
	if err := r.Herdr.TabClose(ctx, id); err != nil && !errors.Is(err, herdr.ErrNotOwned) {
		return fmt.Errorf("remove finished agent %s: %w", id, err)
	}
	return nil
}

// faCloseTimeout bounds closing a terminal whose launch was cut.
const faCloseTimeout = 30 * time.Second

// faCloseContext is the context to close a failed launch's tab under. Under hc the
// launch may have failed because ctx ended, and the terminal it had already started
// is still there to be closed (R23), which a dead context could not do. The TUI
// backend's close keeps the caller's context, as it always had (S1.6).
func faCloseContext(ctx context.Context, tabID string) (context.Context, context.CancelFunc) {
	if !herdr.IsHCID(tabID) {
		return ctx, func() {}
	}
	return context.WithTimeout(context.WithoutCancel(ctx), faCloseTimeout)
}

// tagPane makes a run legible in Herdr's own agents list.
//
// Without this every bermuda pane shows up as a generic "claude" with no
// indication of which job it is, which run, or why it is waiting. The tokens
// are also what the bermuda agent view filters and sorts on.
func (r *Runner) tagPane(ctx context.Context, run *Run, job Job, phase string) {
	if run.PaneID == "" {
		return
	}
	meta := herdrcli.PaneMetadata{
		DisplayAgent: "bermuda:" + job.ID,
		Title:        job.ID,
		Tokens: map[string]string{
			TokenJob:        job.ID,
			"bermuda_run":   run.RunID,
			"bermuda_phase": phase,
		},
		// Deliberately no state labels: overriding what "blocked" or "working"
		// read as would redefine Herdr's own status vocabulary, and bermuda
		// should describe its runs without changing what Herdr's words mean.
	}
	if err := r.Herdr.ReportPaneMetadata(ctx, run.PaneID, PluginSource, meta); err != nil {
		// Metadata is cosmetic: a run must not fail because its label did not
		// stick.
		run.MetaErr = err
	}
}

// promptAndClassify submits the prompt, archives the transcript, decides the
// outcome, and reclaims the tab when the run finished cleanly. It is shared by
// fresh runs and by persistent agents being prompted again.
//
// The prompt is the first thing the run types into the agent, so under hc it waits
// for the agent to have reported a status (R24).
func (r *Runner) promptAndClassify(ctx context.Context, run *Run, job Job, runDir string) (*Run, error) {
	return r.fcPromptAndClassify(ctx, run, job, runDir, nil)
}

// fcPromptAndClassify is promptAndClassify for a run that may already have typed
// something: submit is then how the prompt is typed, and nothing is waited for. nil
// means the prompt is the first.
func (r *Runner) fcPromptAndClassify(ctx context.Context, run *Run, job Job, runDir string, submit fcSubmit) (*Run, error) {
	// The submitted text is always one short line pointing at a file.
	// Submitting the job prompt directly does not scale: real prompts are long
	// and multi-line, and anything multi-line trips the agent's bracketed-paste
	// handling and is never submitted at all.
	//
	// Paths are resolved here rather than passed as $BERMUDA_RUN_DIR, since
	// expanding a variable would itself require shell permission, and a
	// persistent agent's shell has an older run's value anyway.
	// Label the pane before the work starts, so it is identifiable in Herdr's
	// agents list for the whole run rather than only once it finishes. Both
	// the fresh and the reused-agent paths arrive here.
	r.tagPane(ctx, run, job, "running")

	promptPath := filepath.Join(runDir, "prompt.md")
	resultPath := filepath.Join(runDir, "result.json")
	body := job.Prompt + ALogContract(r.StateDir) + ImproveContract(r.StateDir) + "\n" + fmt.Sprintf(resultContract, resultPath) + "\n"
	if err := os.WriteFile(promptPath, []byte(body), statefs.File); err != nil {
		return run, run.fail(fmt.Errorf("write prompt: %w", err))
	}
	pointer := fmt.Sprintf("Read the file %s and do exactly what it says.", promptPath)

	if submit == nil {
		var err error
		if submit, err = r.fcAwaitStart(ctx, run.AgentName); err != nil {
			return r.fcFinishUnprompted(ctx, run, job, runDir, err)
		}
	}

	// The job's budget starts here: getting the agent up is not the job's time, as it
	// is not when the TUI backend's launch does it.
	deadline := r.resultDeadline(job)
	status, promptErr := r.prompt(ctx, run.AgentName, pointer, job.Timeout, submit)
	if refused, ok := faRefusedPrompt(promptErr); ok {
		// Nothing was typed and nothing was lost sight of: hc said what state the
		// agent is in, and no result can come of waiting on it (R19).
		return r.faFinish(ctx, run, job, runDir, refused, nil)
	}
	run.Status = status

	// The wait ended without bermuda having watched the agent settle. Whatever
	// went wrong went wrong on our side of the glass — herdr lost the process,
	// a control call failed, the prompt was never seen to land — and none of
	// that is evidence the agent stopped working. It observably does not stop:
	// the incident this guards against had herdr report agent_not_running
	// thirty seconds in while the agent went on to finish the job ten minutes
	// later and write its result file.
	//
	// result.json is the only authority on the outcome, so wait for it for the
	// rest of the budget the job was given rather than declaring the run
	// resultless at the moment we went blind.
	if lostSight(promptErr) {
		r.awaitResult(ctx, runDir, deadline)
	} else if promptErr == nil && (status == herdrcli.StatusIdle || faMayBeLive(run, status)) {
		// Idle is the end of a turn, not of a run. An agent that ends its
		// turn waiting on a background task is re-invoked when that task
		// exits, and goes on to finish. Parking it here handed a live agent
		// to overwatch, which retried it into the worktree the first agent
		// was still using; the first one merged its PR and removed that
		// worktree six minutes later, under the retry.
		run.Status = r.watchIdle(ctx, run.AgentName, runDir, deadline)
		status = run.Status
	}
	return r.faFinish(ctx, run, job, runDir, status, promptErr)
}

// faFinish ends a run whose agent will not be waited for any longer: it archives
// the transcript, decides the outcome, and reclaims the tab when the run finished
// cleanly. status is the agent's last, promptErr what ended the prompt's wait.
func (r *Runner) faFinish(ctx context.Context, run *Run, job Job, runDir string, status herdrcli.AgentStatus, promptErr error) (*Run, error) {
	run.Status = status

	// Archive the transcript for humans regardless of outcome. It is never read
	// for the outcome — result.json remains the sole authority — and the one
	// thing it is read for is the quota banner in usageLimitLine, which only
	// ever changes the words in the park note.
	if transcript, err := r.Herdr.AgentRead(ctx, run.AgentName); err == nil {
		_ = os.WriteFile(filepath.Join(runDir, "transcript.txt"), []byte(transcript), statefs.File)
		run.transcript = transcript
	}

	r.classify(run, status, promptErr)
	run.EndedAt = time.Now()

	// Re-label with the outcome. A parked pane stays open, so this is what it
	// will read as until a human deals with it.
	phase := string(run.Outcome)
	if run.ParkReason != "" {
		phase = string(run.Outcome) + ": " + string(run.ParkReason)
	}
	r.tagPane(ctx, run, job, phase)

	// Only a clean, successful run reclaims its tab, and a persistent agent
	// keeps its tab by definition: closing it would destroy the conversation
	// the job exists to continue.
	if run.Outcome == OutcomeDone && !job.Persistent {
		if err := r.Herdr.TabClose(ctx, run.TabID); err != nil {
			run.Err = fmt.Errorf("close tab: %w", err)
		}
	}
	return run, run.Err
}

// withRunDirAccess grants the agent write access to its own run directory.
//
// The run dir lives outside the job's working directory, and permission modes
// such as claude's acceptEdits only cover the working directory. Without this
// the agent parks on an approval prompt for the one file bermuda requires it
// to write. This widens access by exactly one bermuda-owned directory, which
// is narrower than relaxing the permission mode itself.
func withRunDirAccess(kind string, args []string, runDir string) []string {
	if kind != "claude" {
		// Other agent kinds have their own flags; until they are modelled,
		// leave the caller's arguments untouched.
		return args
	}
	for _, a := range args {
		if a == "--add-dir" {
			return args // caller is managing directory access itself
		}
	}
	return append(append([]string{}, args...), "--add-dir", runDir)
}

// clearAgent wipes a reused agent's context before the next job.
//
// Without this, every run on a persistent agent inherits the previous run's
// conversation: the agent starts each job already primed with unrelated work,
// which both wastes context and lets one job's assumptions leak into another.
func (r *Runner) clearAgent(ctx context.Context, agent string, submit fcSubmit) error {
	// /clear is submitted as an ordinary prompt because it is typed into the
	// same input. It is a local command, so the agent settles immediately
	// rather than working; a short timeout keeps a wedged agent from stalling
	// the run.
	if _, err := r.prompt(ctx, agent, "/clear", 30*time.Second, submit); err != nil {
		if herdrcli.Code(err, "timeout") || herdrcli.Code(err, "agent_prompt_stalled") {
			// The agent did not report a state change for a command that does
			// no work. Treat the context as cleared rather than failing the
			// run over a detection artifact.
			return nil
		}
		return err
	}
	return nil
}

// faRefusedPrompt reports the state of an agent that would not take a prompt, when
// that is what err is (R19): hc refuses to type into an agent sitting at a dialog,
// where the text would answer it, and into a terminal whose program has ended, and
// says which. Both are what the wait after a prompt could have ended with, and mean
// the same here. Only the hc backend returns such errors.
func faRefusedPrompt(err error) (herdrcli.AgentStatus, bool) {
	switch {
	case herdr.IsKind(err, "blocked"):
		return herdrcli.StatusBlocked, true
	case herdr.IsKind(err, "finished"):
		return herdrcli.StatusDone, true
	}
	return herdrcli.StatusUnknown, false
}

// faMayBeLive reports whether status "done" leaves open that the agent is still
// there (R16). On the TUI backend it does not: done is a session that exited. An
// agent under hc reports done at the end of any turn nobody was watching, which for
// a headless run is every turn, and so does a terminal that has finished;
// watchIdle tells the two apart.
func faMayBeLive(run *Run, status herdrcli.AgentStatus) bool {
	return status == herdrcli.StatusDone && herdr.IsHCID(run.PaneID)
}

// faResumer is a backend that can tell whether an agent has begun on a prompt it
// had reported as stalled (herdr.HC). The TUI backend's stall is settled with
// AgentGet instead.
type faResumer interface {
	FaPromptResume(ctx context.Context, target string, stalled error, timeout time.Duration) (herdrcli.AgentStatus, error)
}

// fcSubmit types one prompt into an agent and waits for its turn to settle:
// Backend.AgentPrompt, with the agent already chosen.
type fcSubmit func(ctx context.Context, text string, timeout time.Duration) (herdrcli.AgentStatus, error)

// fcSubmitTo is the plain one.
func (r *Runner) fcSubmitTo(agent string) fcSubmit {
	return func(ctx context.Context, text string, timeout time.Duration) (herdrcli.AgentStatus, error) {
		return r.Herdr.AgentPrompt(ctx, agent, text, timeout)
	}
}

// fcStarter is a backend whose launch does not wait for the agent to come up
// (herdr.HC). The TUI backend's does: "herdr agent start" returns once the agent is
// interactive, and fails when it stops at a dialog instead.
type fcStarter interface {
	FcAwaitStart(ctx context.Context, target string, timeout time.Duration) (*herdr.FcStarted, error)
	FcPromptStarted(ctx context.Context, started *herdr.FcStarted, text string, timeout time.Duration) (herdrcli.AgentStatus, error)
}

// fcAwaitStart makes sure there is an agent to type into before a run types
// anything (R24), and returns how to submit that first prompt. The backend submits
// it from the look that saw the agent, so an agent that is up is not looked at twice.
func (r *Runner) fcAwaitStart(ctx context.Context, agent string) (fcSubmit, error) {
	starter, ok := r.Herdr.(fcStarter)
	if !ok {
		return r.fcSubmitTo(agent), nil
	}
	started, err := starter.FcAwaitStart(ctx, agent, r.fcStartTimeout())
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, text string, timeout time.Duration) (herdrcli.AgentStatus, error) {
		return starter.FcPromptStarted(ctx, started, text, timeout)
	}, nil
}

func (r *Runner) fcStartTimeout() time.Duration {
	if r.StartTimeout == 0 {
		return fcDefaultStartTimeout
	}
	return r.StartTimeout
}

// fcFinishUnprompted ends a run whose agent was never typed anything, err being why
// fcAwaitStart gave up. Nobody told the agent what to do, so no result can come of
// waiting for one, whatever is left of the job's budget.
//
// A silent agent parks blocked: only a person can answer the dialog it is at, and
// its terminal stays open for that. One that ended is a finished terminal like any
// other (R19). Anything else is bermuda not having been able to look.
func (r *Runner) fcFinishUnprompted(ctx context.Context, run *Run, job Job, runDir string, err error) (*Run, error) {
	var not *herdr.FcNotStarted
	switch {
	case !errors.As(err, &not):
		return r.faFinish(ctx, run, job, runDir, herdrcli.StatusUnknown, err)
	case not.Finished:
		return r.faFinish(ctx, run, job, runDir, herdrcli.StatusDone, nil)
	}
	run.fcNote = not.Error()
	return r.faFinish(ctx, run, job, runDir, herdrcli.StatusBlocked, nil)
}

// promptAttempts bounds resubmission when an agent swallows the first prompt.
const promptAttempts = 3

// prompt submits the job prompt, resubmitting if the agent's TUI dropped it.
//
// An agent reports interactive_ready before its TUI reliably accepts input, so
// the first submission can vanish with no state change at all: herdr reports
// agent_prompt_stalled and the input box is left empty. Resubmitting is safe
// only when the agent is still not working — if it did start, the prompt did
// land and we must wait rather than send it twice.
//
// submit makes the first attempt; the others are plain ones.
func (r *Runner) prompt(ctx context.Context, agent, text string, timeout time.Duration, submit fcSubmit) (herdrcli.AgentStatus, error) {
	var lastErr error
	for attempt := 0; attempt < promptAttempts; attempt++ {
		status, err := submit(ctx, text, timeout)
		submit = r.fcSubmitTo(agent)
		if err == nil || !herdrcli.Code(err, "agent_prompt_stalled") {
			return status, err
		}
		lastErr = err

		if resumer, ok := r.Herdr.(faResumer); ok {
			// The pause comes before the question here: what matters is whether the
			// agent has begun by the time the prompt would be typed again. A status
			// is not enough to tell (R19): a short turn may have come and gone, and
			// an agent at work may never have been given the prompt.
			select {
			case <-ctx.Done():
				return herdrcli.StatusUnknown, ctx.Err()
			case <-time.After(2 * time.Second):
			}
			status, err := resumer.FaPromptResume(ctx, agent, err, timeout)
			if !herdrcli.Code(err, "agent_prompt_stalled") {
				return status, err
			}
			continue
		}

		ag, getErr := r.Herdr.AgentGet(ctx, agent)
		if getErr == nil && ag.AgentStatus == herdrcli.StatusWorking {
			// The prompt did land; the stall was only a detection lag.
			if waitErr := r.Herdr.AgentWait(ctx, agent, timeout); waitErr != nil {
				return herdrcli.StatusUnknown, waitErr
			}
			ag, err = r.Herdr.AgentGet(ctx, agent)
			if err != nil {
				return herdrcli.StatusUnknown, err
			}
			return ag.AgentStatus, nil
		}

		select {
		case <-ctx.Done():
			return herdrcli.StatusUnknown, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return herdrcli.StatusUnknown, lastErr
}

// lostSight reports whether a prompt wait ended by bermuda losing track of the
// agent rather than by watching it settle.
//
// A timeout is excluded: there the agent was watched for the whole budget and
// never settled, so there is nothing left to wait for and nothing was lost.
// Every other error means the observation failed, not the work.
func lostSight(promptErr error) bool {
	return promptErr != nil && !herdrcli.Code(promptErr, "timeout")
}

// resultDeadline is how long a run may still produce result.json after bermuda
// loses sight of its agent.
//
// The job's own timeout is the budget it declared, so that is the bound. A job
// that declared none would otherwise be waited on forever, holding a scheduler
// slot for an agent that may genuinely be dead, so it gets a fixed grace
// instead.
func (r *Runner) resultDeadline(job Job) time.Time {
	if job.Timeout > 0 {
		return time.Now().Add(job.Timeout)
	}
	grace := r.ResultGrace
	if grace <= 0 {
		grace = defaultResultGrace
	}
	return time.Now().Add(grace)
}

// awaitResult polls the run directory until result.json appears or the deadline
// passes. The file is what the agent writes when it finishes; nothing else is
// consulted, precisely because the thing that was consulted — herdr's view of
// the process — is what turned out to be wrong.
func (r *Runner) awaitResult(ctx context.Context, runDir string, deadline time.Time) {
	poll := r.ResultPoll
	if poll <= 0 {
		poll = defaultResultPoll
	}
	for {
		if _, err := readResult(runDir); err == nil {
			return
		}
		if !time.Now().Before(deadline) {
			return
		}
		wait := poll
		if left := time.Until(deadline); left < wait {
			wait = left
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// watchIdle keeps watching an agent that settled idle without writing
// result.json, until the file appears, the agent can no longer produce it, or
// the deadline passes. It returns the agent's last observed status.
//
// Only two observations end the watch early. "done" means the session exited,
// so nothing more can be written (except from a live agent under hc, where it is
// one more word for idle: R16). "blocked" means the agent went back to work
// and is now waiting on a human, which is its own park reason. An idle or
// working agent is still alive and may yet finish; so may one herdr briefly
// fails to report, so a failed lookup keeps watching the file rather than
// declaring the run resultless.
func (r *Runner) watchIdle(ctx context.Context, agent, runDir string, deadline time.Time) herdrcli.AgentStatus {
	poll := r.ResultPoll
	if poll <= 0 {
		poll = defaultResultPoll
	}
	last := herdrcli.StatusIdle
	for {
		if _, err := os.Stat(filepath.Join(runDir, "result.json")); err == nil {
			return last
		}
		// The lookup shares the watch's budget: a herdr call that hangs must
		// not hold the run open past the deadline the job declared.
		getCtx, cancel := context.WithDeadline(ctx, deadline)
		ag, err := r.Herdr.AgentGet(getCtx, agent)
		cancel()
		if err == nil {
			last = ag.AgentStatus
			ended := last == herdrcli.StatusDone && (!herdr.IsHCID(ag.PaneID) || fxHCFinished(ag))
			if ended || last == herdrcli.StatusBlocked {
				return last
			}
		}
		if !time.Now().Before(deadline) {
			return last
		}
		wait := poll
		if left := time.Until(deadline); left < wait {
			wait = left
		}
		select {
		case <-ctx.Done():
			return last
		case <-time.After(wait):
		}
	}
}

// classify decides the run's outcome from result.json, falling back to the
// agent's last status. result.json wins whenever it is readable: "done" from
// herdr only means the process ended, not that the work succeeded.
func (r *Runner) classify(run *Run, status herdrcli.AgentStatus, promptErr error) {
	res, readErr := readResult(run.RunDir)
	if readErr == nil {
		run.Result = res
		// Clear the pessimistic default set before the run started.
		run.ParkReason = ""
		if res.Status == "ok" {
			run.Outcome = OutcomeDone
		} else {
			run.Outcome = OutcomeFailed
		}
		return
	}

	run.Outcome = OutcomeParked
	switch {
	case status == herdrcli.StatusBlocked:
		run.ParkReason = ParkBlocked
	case promptErr != nil && herdrcli.Code(promptErr, "timeout"):
		run.ParkReason = ParkTimeout
	case !os.IsNotExist(readErr):
		// The file is there and unreadable, which is the agent's mistake and
		// says so regardless of what happened to the process.
		run.ParkReason = ParkBadResult
	case lostSight(promptErr):
		// Waited out the budget above and still nothing. The honest reading is
		// that the agent was lost, not that it chose to write no result.
		run.ParkReason = ParkAgentLost
	default:
		run.ParkReason = ParkNoResult
	}
	if promptErr != nil && !herdrcli.Code(promptErr, "timeout") {
		_ = run.fail(promptErr)
	}
	run.recordPark()
}

// agentName builds a herdr-legal agent name: it must start with a lowercase
// letter and contain only lowercase letters, digits, '-' or '_', 1-32 chars.
// Job ids and run ids are user- and timestamp-derived, so both are sanitized
// and the result is truncated to fit.
func agentName(jobID, runID string) string {
	name := sanitizeAgentName("bm-" + jobID + "-" + runID)
	if len(name) > 32 {
		// Keeping the tail looks right -- run ids differ at the end -- but a run
		// id is "<timestamp>-<job id>", so for any job whose id is long enough
		// the tail is the job id plus the clock part of the timestamp and the
		// date is what gets cut. Two runs of rt-template-daily a day apart were
		// both named "t190002z-rt-template-daily", herdr refused the second with
		// agent_name_taken, and the run died before it wrote anything.
		//
		// So keep the readable head and append a digest of the whole name, the
		// same shape persistentAgentName uses: the digest covers the timestamp
		// whether or not it survived truncation.
		sum := fnv.New32a()
		_, _ = sum.Write([]byte(name))
		digest := strconv.FormatUint(uint64(sum.Sum32()), 36)
		head := strings.TrimRight(name[:31-len(digest)], "-_")
		name = head + "-" + digest
	}
	return name
}

func sanitizeAgentName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" || out[0] < 'a' || out[0] > 'z' {
		out = "bm-" + out
	}
	return out
}

// ReadResult reads a run's result file.
//
// Exported because reconciliation needs it: a run's outcome lives in this file,
// not in the process that started it, so the outcome survives the death of
// whatever was supervising the run.
func ReadResult(runDir string) (*Result, error) { return readResult(runDir) }

func readResult(runDir string) (*Result, error) {
	b, err := os.ReadFile(filepath.Join(runDir, "result.json"))
	if err != nil {
		return nil, err
	}
	var res Result
	if err := json.Unmarshal(b, &res); err != nil {
		return nil, fmt.Errorf("parse result.json: %w", err)
	}
	return &res, nil
}

// ensureWorkspace returns the workspace bermuda owns, creating it when there is
// none. It is bermuda's own by having been created by bermuda and recorded —
// not by being called Bermuda, which is a name anybody may already have used.
func (r *Runner) ensureWorkspace(ctx context.Context, cwd string) (*herdrcli.Workspace, error) {
	return EnsureWorkspace(ctx, r.Herdr, r.StateDir, cwd)
}

// spaceFor is which workspace this run's tab goes in: the one the job named, or
// bermuda's own.
//
// A named space that herdr no longer has falls back rather than failing. The
// space is where the run is *legible* — it decides which thread the agents in it
// share — and a run refused because its window was closed would make a
// coordination convenience into the thing that stops the work.
//
// Under hc only the answer that there is no such space means that it has gone (R32).
// Its terminals carry the space as a label, which is how closing the space ends them,
// so a run put elsewhere because of one failed look would outlive its flow. The look
// is made again, and if there is still no answer the run fails with the reason.
func (r *Runner) spaceFor(ctx context.Context, job Job) (string, error) {
	if id := strings.TrimSpace(job.WorkspaceID); id != "" {
		get := func() (*herdrcli.Workspace, error) { return r.Herdr.WorkspaceGet(ctx, id) }
		strict := herdr.IsHCID(id) && fcOnHC(r.Herdr)
		if strict {
			get = fcAnswered(ctx, herdr.CodeWorkspaceGone, get)
		}
		ws, err := get()
		if err == nil && ws != nil {
			return ws.WorkspaceID, nil
		}
		if strict && err != nil && !herdrcli.Code(err, herdr.CodeWorkspaceGone) {
			return "", fmt.Errorf("look up space %s: %w", id, err)
		}
	}
	ws, err := r.ensureWorkspace(ctx, job.CWD)
	if err != nil {
		return "", err
	}
	return ws.WorkspaceID, nil
}

// fcFindPersistent looks for a persistent job's agent. Under hc a look that failed is
// made again, for the same reason as in spaceFor: only the "gone" class says that
// there is no agent to reuse.
func (r *Runner) fcFindPersistent(ctx context.Context, agent string) (*herdrcli.Agent, error) {
	get := func() (*herdrcli.Agent, error) { return r.Herdr.AgentGet(ctx, agent) }
	if fcOnHC(r.Herdr) {
		get = fcAnswered(ctx, herdr.CodeAgentGone, get)
	}
	return get()
}

// fcOnHC reports whether the backend is hc. It asks by method, as EnsureWorkspace
// does and for the same reason.
func fcOnHC(h herdr.Backend) bool {
	_, ok := h.(runSpaceEnsurer)
	return ok
}

// fcLookFor is how long a look at hc that fails is made again, and fcLookEvery the
// pause between two. Variables so that a test can shrink them.
var (
	fcLookFor   = 5 * time.Second
	fcLookEvery = 250 * time.Millisecond
)

// fcAnswered makes a look repeat itself until it has an answer: a result, or the
// error class gone, which says that the thing does not exist. Any other error says
// nothing about it (R32). The look is made at least twice, because a single one that
// hangs can use up fcLookFor on its own; the last error is returned.
func fcAnswered[T any](ctx context.Context, gone string, look func() (T, error)) func() (T, error) {
	return func() (T, error) {
		start := time.Now()
		for made := 1; ; made++ {
			v, err := look()
			if err == nil || herdrcli.Code(err, gone) || ctx.Err() != nil {
				return v, err
			}
			if made > 1 && time.Since(start)+fcLookEvery > fcLookFor {
				return v, err
			}
			select {
			case <-ctx.Done():
				return v, ctx.Err()
			case <-time.After(fcLookEvery):
			}
		}
	}
}
