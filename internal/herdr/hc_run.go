package herdr

// Owner: s2 (runner on hc, S3.*). Do not put helpers other slices share in this
// file; helper names here carry the prefix "run" (Run for the exported one).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// Timing of the waits below. Package variables rather than fields of HC because
// HC is the foundation's type; a test shrinks them and puts them back.
var (
	// runWaitPoll is the least time between two looks at a terminal that is not
	// yet where the caller wants it. hc wait answers at once for a terminal that
	// is already idle, and an agent that has just been launched sits at idle on
	// turn 0 (spec section 0), so without a floor the loop would start two
	// processes as fast as it could.
	runWaitPoll = 500 * time.Millisecond
	// runWaitChunk is the longest one "hc wait" is asked to block. hc checks in
	// when it ends, which costs nothing, and a bounded block means a wait that
	// has lost its terminal cannot hold the caller past its deadline.
	runWaitChunk = 60 * time.Second
	// runWaitSlack is how long past its own --timeout an hc wait process may take
	// before it is killed.
	runWaitSlack = 10 * time.Second
	// faStartWindow is how long an agent gets to show that it took a prompt when hc
	// itself did not see it start: past it the prompt counts as swallowed (R19).
	// herdr's own "agent prompt --wait" allows the same 5 s. It is also how long an
	// agent that was busy when the prompt was typed gets to begin on it once the
	// turn it was busy with has ended.
	faStartWindow = 5 * time.Second
	// faLastLook is the least time a look at a terminal gets, so that the one made
	// as a wait's deadline passes can still be answered.
	faLastLook = 2 * time.Second
	// faLaunchLookFor is how long the terminal of an hc run that gave no answer is
	// looked for (R23), and faLaunchLookEvery the pause between looks.
	faLaunchLookFor   = 2 * time.Second
	faLaunchLookEvery = 250 * time.Millisecond
	// fcStartPoll is the pause between two looks at an agent that has not reported
	// a status yet (R24). claude reports its first about 0.9 s after it was started
	// and a look takes about 25 ms (measured, hc 0.1.23), so this decides how much
	// later than that the first prompt goes in.
	fcStartPoll = 100 * time.Millisecond
)

// runPhaseToken is the pane token the runner puts the run's phase in
// (runner.tagPane). The hc backend turns it into the bermuda.state label.
const runPhaseToken = "bermuda_phase"

// RunBermudaSpaceID is the id of bermuda's own space under hc (S3.2b): the
// virtual space plain jobs run in, in place of the window space the TUI backend
// creates.
const RunBermudaSpaceID = VirtualSpacePrefix + "bermuda"

// fcBoardApp is what bermuda's board calls itself in the status it reports on its
// own terminal (R12).
const fcBoardApp = "bermuda"

// ---------------------------------------------------------------- S3.1 launch

// Launch starts a run's agent headless with "hc run --bg" (S3.1, S3.4).
//
// One call starts the program; nothing is typed into a shell, and no window is
// needed. The terminal carries bermuda.run, bermuda.job and bermuda.agent
// labels (and bermuda.space when the run has a workspace, S3.2a), takes the
// run's agent name as its hc name (S3.2), and is parented to the board's
// terminal when one is open (S3.3) so it shows under it in herdr-app.
//
// The agent is not waited for: that is FcAwaitStart's, which the runner calls
// before the first prompt (R24).
//
// A *Launched comes back only when a terminal exists. Every failure of "hc run"
// is "create tab: ..."; when hc said why, there is no terminal and the Launched is
// nil: a name already held by a live terminal (S3.2) is one of them, and nothing
// is renamed or retried. When it was cut, or failed without saying why, the core
// may have started the program all the same, so the terminal is looked for and
// returned with the error (R23), for the caller to close.
func (h *HC) Launch(ctx context.Context, spec LaunchSpec) (*Launched, error) {
	if spec.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, spec.Timeout)
		defer cancel()
	}
	if err := runCheckSpec(spec); err != nil {
		return nil, fmt.Errorf("create tab: %w", err)
	}
	// Visibility is best-effort (S3.11): no anchor, or no answer about one, is a
	// launch without --parent.
	anchor := h.runAnchor(ctx)
	out, err := h.hc(ctx, runLaunchArgs(spec, anchor)...)
	if err != nil {
		var launched *Launched
		if faLaunchUnanswered(err) {
			// By the run's label as well: the name alone could be another run's, which
			// is then what kept this one from starting.
			launched, _ = h.faFindLaunched(ctx, spec, func(t Terminal) bool { return t.Labels[LabelRun] == spec.RunID })
		}
		return launched, fmt.Errorf("create tab: %w", err)
	}
	var started struct {
		Address string `json:"address"`
	}
	if jerr := json.Unmarshal(bytes.TrimSpace(out), &started); jerr != nil || started.Address == "" {
		// hc said it ran the program but not where. The name is what it was
		// started under, so look it up rather than leave a terminal nobody can
		// close.
		launched, gerr := h.faFindLaunched(ctx, spec, func(Terminal) bool { return true })
		if gerr != nil {
			return nil, fmt.Errorf("create tab: hc run answered without a terminal address (%s): %w", runDescribeOutput(out), gerr)
		}
		return launched, nil
	}
	id := HCID(started.Address)
	return &Launched{PaneID: id, TabID: id}, nil
}

// faLaunchUnanswered reports whether an hc run failed without hc having said what
// became of it: the call was cut (its deadline, or the caller's context), or it
// exited with an error nobody can read. An error hc names (name_taken, ...) is an
// answer, and a program that could not be started at all asked the core nothing.
func faLaunchUnanswered(err error) bool {
	var ce *CallError
	if !errors.As(err, &ce) {
		return false
	}
	// A cut call has no exit status and a kind of ours; the same words with an
	// exit status are hc's own answer.
	cut := ce.ExitCode < 0 && (ce.Kind == "timeout" || ce.Kind == "cancelled")
	return cut || ce.Kind == ""
}

// faFindLaunched looks for the terminal an hc run may have started without naming
// it: the one with the run's agent name, if ours accepts it. It returns the last
// look's error when there is none.
//
// ctx may be what cut the launch, so the search does not end with it. It has its
// own bounds: looks are started for faLaunchLookFor, because the core can be a
// little behind the call that was cut, and each has the usual call deadline. There are
// at least two, because one that hangs outlasts faLaunchLookFor on its own (R37).
func (h *HC) faFindLaunched(ctx context.Context, spec LaunchSpec, ours func(Terminal) bool) (*Launched, error) {
	ctx = context.WithoutCancel(ctx)
	start := time.Now()
	for made := 1; ; made++ {
		t, err := h.GetTerminal(ctx, spec.AgentName)
		if err == nil && t.Address != "" && ours(t) {
			return &Launched{PaneID: t.ID(), TabID: t.ID()}, nil
		}
		if made > 1 && time.Since(start)+faLaunchLookEvery > faLaunchLookFor {
			if err == nil {
				err = fmt.Errorf("terminal %s is not this run's", t.ID())
			}
			return nil, err
		}
		time.Sleep(faLaunchLookEvery)
	}
}

func runDescribeOutput(out []byte) string {
	s := strings.TrimSpace(string(out))
	if s == "" {
		return "empty output"
	}
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80]) + "…"
	}
	return s
}

// runCheckSpec refuses a launch that could not be found or closed again.
func runCheckSpec(spec LaunchSpec) error {
	switch {
	case strings.TrimSpace(spec.AgentName) == "":
		return errors.New("no agent name: a run's terminal is addressed by it")
	case !runLegalName(spec.AgentName):
		return fmt.Errorf("agent name %q is not a name hc accepts (1-32 of a-z 0-9 - _ . starting with a letter or digit, not shaped like an address such as t7)", spec.AgentName)
	case strings.TrimSpace(spec.Kind) == "":
		return errors.New("no agent kind to run")
	case strings.TrimSpace(spec.RunID) == "":
		// bermuda.run is what makes a terminal bermuda's to close (S3.10).
		return errors.New("no run id: the terminal could never be closed")
	}
	return nil
}

// runLaunchArgs is the argument list of S3.1:
//
//	run --bg --outlive-parent --no-notify --name <hcname> --cwd <cwd>
//	    --label bermuda.run=.. --label bermuda.job=.. --label bermuda.agent=..
//	    [--label bermuda.space=..] [--parent <anchor>] -- env K=V... <program> <args>
//
// The program is the kind's (fcProgram). The environment is sorted so the same spec
// always makes the same command.
func runLaunchArgs(spec LaunchSpec, anchor string) []string {
	args := []string{"run", "--bg", "--outlive-parent", "--no-notify", "--name", spec.AgentName}
	if spec.CWD != "" {
		args = append(args, "--cwd", spec.CWD)
	}
	args = append(args, "--label", LabelRun+"="+spec.RunID)
	if spec.JobID != "" {
		args = append(args, "--label", LabelJob+"="+spec.JobID)
	}
	args = append(args, "--label", LabelAgent+"="+spec.AgentName)
	if space := strings.TrimSpace(spec.WorkspaceID); space != "" {
		args = append(args, "--label", LabelSpace+"="+space)
	}
	if anchor != "" {
		args = append(args, "--parent", anchor)
	}
	args = append(args, "--")
	if len(spec.Env) > 0 {
		keys := make([]string, 0, len(spec.Env))
		for k := range spec.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		args = append(args, "env")
		for _, k := range keys {
			args = append(args, k+"="+spec.Env[k])
		}
	}
	args = append(args, fcProgram(spec.Kind))
	return append(args, spec.AgentArgs...)
}

// fcProgram is the program an agent kind runs (R34). A kind is herdr's name for an
// agent, and for these two the program is called something else ("cursor" is the
// editor); "herdr agent start" makes the same substitution on the TUI.
func fcProgram(kind string) string {
	switch kind {
	case "cursor":
		return "cursor-agent"
	case "kiro":
		return "kiro-cli"
	}
	return kind
}

// fcAnchors reports whether runs can be shown under a terminal labelled as the
// anchor: only while the board is what reports a status in it (R29). A board that
// was killed leaves its labels on the shell it ran in, or on whatever program is
// started there next, and herdr-app shows a run under neither.
func fcAnchors(t Terminal) bool {
	return t.Live() && t.Address != "" && t.Status != nil && t.Status.App == fcBoardApp
}

// runAnchor is the address of the open board's terminal, labelled bermuda.anchor=1
// (fcAnchors), or "" when there is none or hc could not say (S3.3, S3.11). With
// several, the lowest address wins, so the choice is the same on every call.
func (h *HC) runAnchor(ctx context.Context) string {
	terms, err := h.ListTerminals(ctx, ListOpts{Labels: map[string]string{LabelAnchor: "1"}})
	if err != nil {
		return ""
	}
	var live []string
	for _, t := range terms {
		if fcAnchors(t) {
			live = append(live, t.Address)
		}
	}
	if len(live) == 0 {
		return ""
	}
	sort.Slice(live, func(i, j int) bool {
		if len(live[i]) != len(live[j]) {
			return len(live[i]) < len(live[j])
		}
		return live[i] < live[j]
	})
	return live[0]
}

// -------------------------------------------------------------- S3.2 resolving

// runLookupName reports whether s could be asked of hc as a terminal name or
// address: 1-32 of a-z 0-9 - _ . Anything else, a TUI pane id such as "w1R:pD"
// for one, is not a terminal of this backend and costs hc no question.
func runLookupName(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	return true
}

// runLegalName reports whether hc will give a terminal this name. Measured on
// hc 0.1.23 (the spec's section 0 leaves out the dot): 1-32 of a-z 0-9 - _ . that
// starts with a letter or a digit and is not shaped like an address (t7, t1b,
// t7x are refused; tt, test, t-1 and 9ab are not). agentName() always starts
// with "bm", so a run's name passes; this is here so a bad one fails with the
// reason before anything is asked of hc.
func runLegalName(s string) bool {
	if !runLookupName(s) {
		return false
	}
	if c := s[0]; (c < 'a' || c > 'z') && (c < '0' || c > '9') {
		return false
	}
	if s[0] == 't' && len(s) > 1 && s[1] >= '0' && s[1] <= '9' {
		rest := s[2:]
		for _, r := range rest {
			if !(r >= 'a' && r <= 'z') && !(r >= '0' && r <= '9') {
				return true // "t7-x": not an address
			}
		}
		return false
	}
	return true
}

// runResolve finds the terminal an Agent* call means (S3.2). A target is
//
//   - an id this backend handed out, "hc:t7": that terminal, finished or not;
//   - otherwise a bermuda agent name: the live terminal labelled
//     bermuda.agent=<name>, and failing that the terminal hc itself calls <name>
//     (live, or finished and not yet removed).
//
// Only the "hc:" prefix makes something an address. A bare "t7" is not a name hc
// would give a terminal (it refuses id-shaped names), but hc's own lookup reads
// it as the address, so it goes the name way and is still found. A terminal that
// does not exist, and a target that cannot be one of ours, are the "gone" error
// class reconcile already reads as gone.
func (h *HC) runResolve(ctx context.Context, target string) (Terminal, error) {
	target = strings.TrimSpace(target)
	if IsHCID(target) {
		t, err := h.GetTerminal(ctx, target)
		return runResolved(t, err, target)
	}
	if !runLookupName(target) {
		return Terminal{}, GoneError(target)
	}
	terms, err := h.ListTerminals(ctx, ListOpts{Labels: map[string]string{LabelAgent: target}})
	if err != nil {
		return Terminal{}, err
	}
	for _, t := range terms {
		if t.Live() && t.Address != "" {
			return t, nil
		}
	}
	t, err := h.GetTerminal(ctx, target)
	return runResolved(t, err, target)
}

func runResolved(t Terminal, err error, target string) (Terminal, error) {
	if IsNotFound(err) {
		return Terminal{}, GoneError(target)
	}
	if err != nil {
		return Terminal{}, err
	}
	return t, nil
}

// runAddress is the hc address of a target, for calls that only need to name
// the terminal. An "hc:" id costs no lookup.
func (h *HC) runAddress(ctx context.Context, target string) (string, error) {
	target = strings.TrimSpace(target)
	if IsHCID(target) {
		if addr := TrimHCID(target); addr != "" {
			return addr, nil
		}
		return "", GoneError(target)
	}
	t, err := h.runResolve(ctx, target)
	if err != nil {
		return "", err
	}
	return t.Address, nil
}

// ----------------------------------------------------------- S3.6 agent state

// runStatusOf maps a terminal to the status the runner reads (S3.6): the
// agent's reported state for a live terminal, unknown when it reports none, and
// done for a finished terminal. A finished terminal is not an error: it is what
// ends the runner's watch for a result file.
//
// "error" is hc's fifth state, one herdr has no word for: the turn ended on an API
// error or a quota refusal. The agent is at rest and can be prompted again, which
// is what idle means, so it is idle from here on (R17).
func runStatusOf(t Terminal) herdrcli.AgentStatus {
	if !t.Live() {
		return herdrcli.StatusDone
	}
	if t.Status == nil {
		return herdrcli.StatusUnknown
	}
	switch t.Status.State {
	case "idle", "error":
		return herdrcli.StatusIdle
	case "working":
		return herdrcli.StatusWorking
	case "blocked":
		return herdrcli.StatusBlocked
	case "done":
		return herdrcli.StatusDone
	}
	return herdrcli.StatusUnknown
}

// runSettled reports whether a status is the end of a turn: idle, done or
// blocked, herdr's own settled set.
func runSettled(s herdrcli.AgentStatus) bool {
	return s == herdrcli.StatusIdle || s == herdrcli.StatusDone || s == herdrcli.StatusBlocked
}

// AgentGet reports an agent's state (S3.6). The target is an "hc:tN" id or a
// bermuda agent name (S3.2). PaneID and TabID are the terminal's "hc:tN": a
// persistent agent that is reused is recorded under them.
func (h *HC) AgentGet(ctx context.Context, target string) (*herdrcli.Agent, error) {
	t, err := h.runResolve(ctx, target)
	if err != nil {
		return nil, err
	}
	return runAgentOf(t), nil
}

func runAgentOf(t Terminal) *herdrcli.Agent {
	a := &herdrcli.Agent{
		Name:        t.Labels[LabelAgent],
		AgentStatus: runStatusOf(t),
		PaneID:      t.ID(),
		TabID:       t.ID(),
		CWD:         t.CWD,
	}
	if a.Name == "" {
		a.Name = t.Name
	}
	if space := strings.TrimSpace(t.Labels[LabelSpace]); space != "" {
		a.WorkspaceID = HCID(space)
	}
	if t.Status != nil {
		a.Agent = t.Status.App
		a.InteractiveReady = t.Live() && t.Status.State != ""
	}
	if t.Foreground != nil {
		if a.Agent == "" {
			a.Agent = t.Foreground.Name
		}
		if t.Foreground.CWD != "" {
			// Where the agent works (R30); the terminal's own is where it was opened.
			a.CWD = t.Foreground.CWD
		}
	}
	return a
}

// ------------------------------------------------------------- R24 agent start

// FcStarted is an agent that has reported a status, as the look that saw it found
// it. FcPromptStarted types the prompt from that look, so knowing that the agent is
// there costs hc no question AgentPrompt would not have asked.
type FcStarted struct {
	target string
	seen   Terminal
}

// FcNotStarted is an agent that cannot be given a prompt because it never reported
// a status (R24). Nothing was typed into it.
type FcNotStarted struct {
	// ID is the terminal, "hc:t7".
	ID string
	// Finished: its program has ended. Otherwise it is still there and silent.
	Finished bool
	// Waited is how long it was given.
	Waited time.Duration
}

func (e *FcNotStarted) Error() string {
	if e.Finished {
		return fmt.Sprintf("the agent in %s ended before it reported a status; nothing was typed", e.ID)
	}
	return fmt.Sprintf("the agent in %s never reported a status within %s, so nothing was typed: it is at a start-up dialog, or its hc integration is missing", e.ID, e.Waited)
}

// FcAwaitStart waits up to timeout for an agent to report a status, any status, and
// returns it ready for its first prompt (R24). One that has already reported costs a
// single look.
//
// hc refuses to type into an agent it knows to be blocked, but it can only know what
// the agent reports: one that stops at a dialog on its way up has reported nothing,
// so hc types the prompt into the dialog, and no turn ever comes of it.
//
// The error is a *FcNotStarted when the agent was still silent at the end, or its
// terminal finished meanwhile. A look that fails in any other way is made again
// (R19); if none succeeded, the error is of the class "agent_prompt_stalled",
// because then nobody knows what the agent reported. A terminal that does not exist
// is the "gone" class, and a ctx that ends is its error.
func (h *HC) FcAwaitStart(ctx context.Context, target string, timeout time.Duration) (*FcStarted, error) {
	deadline := time.Now().Add(timeout)
	t, err := h.faResolve(ctx, target, fcStartPoll, deadline)
	if err != nil {
		if herdrcli.Code(err, CodeAgentGone) || ctx.Err() != nil {
			return nil, err
		}
		return nil, faStalled(nil, "%s could not be looked up within %s, nothing was typed: %v", target, timeout, err)
	}
	for {
		switch {
		case !t.Live():
			return nil, &FcNotStarted{ID: t.ID(), Finished: true, Waited: timeout}
		case t.Status != nil && t.Status.State != "":
			return &FcStarted{target: target, seen: t}, nil
		}
		pause := time.Until(deadline)
		if pause <= 0 {
			return nil, &FcNotStarted{ID: t.ID(), Waited: timeout}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(min(pause, fcStartPoll)):
		}
		next, err := h.faLook(ctx, t.Address, deadline)
		switch {
		case err == nil:
			t = next
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case IsNotFound(err):
			return nil, GoneError(target)
		}
	}
}

// FcPromptStarted is AgentPrompt for an agent FcAwaitStart has just returned.
func (h *HC) FcPromptStarted(ctx context.Context, started *FcStarted, text string, timeout time.Duration) (herdrcli.AgentStatus, error) {
	return h.fcPromptFrom(ctx, started.target, started.seen, text, timeout)
}

// ---------------------------------------------------- S3.5 / S3.7 prompt, wait

// AgentPrompt submits a prompt and waits for the turn to settle (S3.5).
//
// It types the prompt with the S2.7 retry rule, exactly as given (R13), and then
// waits until the turn that prompt started has ended with the agent idle, done or
// blocked, returning that status. Which turn that is, is faPromptWatch's to say; an
// idle agent on the turn it was already on is not it, because hc reports idle at
// turn 0 for an agent that has been launched but has not begun its task (spec
// section 0).
//
// timeout is how long the agent may take once the prompt is typed; 0 means only
// ctx bounds it. When it passes the error is *herdrcli.Error{Code:"timeout"}
// and the status returned is the last one seen, which is what the runner needs
// to tell a blocked agent from a slow one.
//
// Code "agent_prompt_stalled" is a prompt that has to be sent again: hc could not
// be got to type it at all, or typed it and the agent never began on it (R19).
// Before sending it again, FaPromptResume says whether the agent began after all.
// A send that failed any other way, or was cancelled, is passed on as it is.
func (h *HC) AgentPrompt(ctx context.Context, target, text string, timeout time.Duration) (herdrcli.AgentStatus, error) {
	t, err := h.faResolve(ctx, target, h.sendRetryEvery(), time.Now().Add(h.sendRetryFor()))
	if err != nil {
		if herdrcli.Code(err, CodeAgentGone) || ctx.Err() != nil {
			return herdrcli.StatusUnknown, err
		}
		return herdrcli.StatusUnknown, faStalled(nil, "%s could not be looked up, nothing was typed: %v", target, err)
	}
	return h.fcPromptFrom(ctx, target, t, text, timeout)
}

// fcPromptFrom is AgentPrompt from the point where the agent has been looked at: t
// is that look.
func (h *HC) fcPromptFrom(ctx context.Context, target string, t Terminal, text string, timeout time.Duration) (herdrcli.AgentStatus, error) {
	sent, err := h.faSendPrompt(ctx, t.Address, text)
	if err != nil {
		if IsKind(err, "unavailable") {
			return herdrcli.StatusUnknown, faStalled(nil, "%s is not accepting input, nothing was typed: %v", target, err)
		}
		return herdrcli.StatusUnknown, err
	}
	return h.faSettlePrompt(ctx, target, t, faWatchPrompt(t, sent), timeout)
}

// FaPromptResume is asked before a prompt that AgentPrompt reported as stalled is
// sent again. If the agent has begun on it in the meantime, it waits for the turn
// as AgentPrompt would have and returns what AgentPrompt would have. If not, it
// returns an error of the same class, "agent_prompt_stalled", at once: sending
// again is safe.
func (h *HC) FaPromptResume(ctx context.Context, target string, stalled error, timeout time.Duration) (herdrcli.AgentStatus, error) {
	var s *faStall
	if !errors.As(stalled, &s) || s.sent == nil {
		return herdrcli.StatusUnknown, stalled // nothing was typed, so nothing can have begun
	}
	return h.faSettlePrompt(ctx, target, s.sent.seen, faPromptWatch{ended: s.sent.ended, unproven: true, startBy: time.Now()}, timeout)
}

// faStall is a stalled prompt: the class the runner resends on, and, when the text
// was typed, what is needed to recognise a turn that began late.
type faStall struct {
	err  *herdrcli.Error
	sent *faSent // nil: nothing was typed
}

type faSent struct {
	seen  Terminal // the terminal as last seen
	ended int      // the turns that had ended when the text went in
}

func (s *faStall) Error() string { return s.err.Error() }
func (s *faStall) Unwrap() error { return s.err }

func faStalled(sent *faSent, format string, args ...any) error {
	return &faStall{err: PromptStalledError(format, args...), sent: sent}
}

// faPromptWatch follows one prompt from the moment it was typed and says when the
// turn it started is over.
//
// hc's turn number goes up when a turn ends, not when it begins (measured on hc
// 0.1.23; a turn that ends blocked or in error counts too). So the prompt's turn is
// over when the number is past what it was when the text went in. Two things can
// make that number mislead, and each has a field: the agent may never have begun on
// the prompt, and it may have been busy with something else when it was typed.
type faPromptWatch struct {
	// ended is how many turns had ended when the text went in.
	ended int
	// unproven: hc watched the agent after typing and did not see it start. Until a
	// sign that it did, the prompt may have been swallowed; by startBy it was.
	unproven bool
	startBy  time.Time
	// behind: the text was typed into an agent at work on an earlier turn. The next
	// turn to end is that one. The agent may have taken our text into it (claude
	// does, measured: one turn for both), or may go on to a turn of its own for it,
	// after a moment at rest that looks just like the end of the work. nextBy is
	// when that moment has lasted too long for a second turn to be coming.
	behind bool
	nextBy time.Time
	// restedAt is the turn count at that moment.
	restedAt int
}

// faWatchPrompt is the watch for a prompt that hc says it typed into a terminal
// last seen as t.
//
// The count to start from is the one hc took as the text went in, not the one read
// before the send: an earlier turn can end in between, and its end would then be
// taken for ours (H3 of the review). An agent at rest at that moment begins on the
// prompt with its next turn; one at work was behind on it.
func faWatchPrompt(t Terminal, sent SendResult) faPromptWatch {
	w := faPromptWatch{ended: t.Turn, unproven: sent.faNotStarted}
	switch word := sent.faStatusWord(); {
	case word == "":
		// It reports no status: there is no saying what it was doing.
	case word != "working":
		w.ended = max(t.Turn, sent.Turn)
	case sent.Turn == t.Turn || runStatusOf(t) == herdrcli.StatusWorking:
		w.behind, w.ended = true, max(t.Turn, sent.Turn)
	}
	return w
}

// look judges one look at the terminal.
func (w *faPromptWatch) look(t Terminal, now time.Time, deadline time.Time) faVerdict {
	if !t.Live() {
		// A terminal that has ended settles whatever its turn: nothing more can
		// happen in it.
		return faVerdict{done: true}
	}
	status := runStatusOf(t)
	if w.unproven {
		if w.startBy.IsZero() {
			w.startBy = faSooner(now.Add(faStartWindow), deadline)
		}
		switch {
		case t.Turn > w.ended, status == herdrcli.StatusWorking:
			w.unproven = false
		case status == herdrcli.StatusBlocked:
			// It went from idle straight to a question. That ends no turn (measured),
			// so waiting for one would wait for the person's answer.
			return faVerdict{done: true}
		case !now.Before(w.startBy):
			return faVerdict{err: faStalled(&faSent{seen: t, ended: w.ended},
				"%s was typed the prompt but did not start on it", t.ID())}
		default:
			return faVerdict{again: w.startBy.Sub(now)}
		}
	}
	if t.Turn <= w.ended {
		return faVerdict{}
	}
	if !w.behind || status == herdrcli.StatusBlocked {
		return faVerdict{done: runSettled(status)}
	}
	switch {
	case status == herdrcli.StatusWorking:
		// The earlier turn is over and this is the next: the prompt's own.
		w.behind, w.ended = false, t.Turn
		return faVerdict{}
	case !runSettled(status):
		return faVerdict{}
	case w.nextBy.IsZero():
		w.nextBy, w.restedAt = faSooner(now.Add(faStartWindow), deadline), t.Turn
	}
	if t.Turn > w.restedAt || !now.Before(w.nextBy) {
		return faVerdict{done: true}
	}
	return faVerdict{again: w.nextBy.Sub(now)}
}

// faSooner is t, or the deadline when there is one and it comes first.
func faSooner(t, deadline time.Time) time.Time {
	if !deadline.IsZero() && deadline.Before(t) {
		return deadline
	}
	return t
}

// faSettlePrompt waits for the end of the turn w follows.
func (h *HC) faSettlePrompt(ctx context.Context, target string, t Terminal, w faPromptWatch, timeout time.Duration) (herdrcli.AgentStatus, error) {
	deadline := faDeadline(timeout)
	last, err := h.faSettle(ctx, t, deadline, func(t Terminal, now time.Time) faVerdict {
		return w.look(t, now, deadline)
	})
	return runOutcome(target, timeout, last, err)
}

// AgentWait waits until the agent's status is one of until, or one of idle,
// done and blocked when none is given (S3.7), honouring timeout (0: only ctx).
// A terminal that has ended counts as done; one that ended while the caller
// waited for something else is an error, since it can never get there.
func (h *HC) AgentWait(ctx context.Context, target string, timeout time.Duration, until ...herdrcli.AgentStatus) error {
	deadline := faDeadline(timeout)
	t, err := h.faResolve(ctx, target, runWaitPoll, deadline)
	if err != nil {
		if herdrcli.Code(err, CodeAgentGone) || ctx.Err() != nil {
			return err
		}
		return TimeoutError("%s could not be looked up within %s: %v", target, timeout, err)
	}
	want := func(s herdrcli.AgentStatus) bool {
		if len(until) == 0 {
			return runSettled(s)
		}
		for _, u := range until {
			if u == s {
				return true
			}
		}
		return false
	}
	last, err := h.faSettle(ctx, t, deadline, func(t Terminal, _ time.Time) faVerdict {
		return faVerdict{done: want(runStatusOf(t))}
	})
	_, err = runOutcome(target, timeout, last, err)
	return err
}

// runOutcome words what faSettle ended with. A timeout carries the last status
// seen; every other failure carries none.
func runOutcome(target string, timeout time.Duration, last Terminal, err error) (herdrcli.AgentStatus, error) {
	var late *faTimedOut
	switch {
	case err == nil:
		return runStatusOf(last), nil
	case errors.As(err, &late):
		if late.look != nil {
			return runStatusOf(last), TimeoutError("%s did not settle within %s (the last look at it failed: %v)", target, timeout, late.look)
		}
		return runStatusOf(last), TimeoutError("%s did not settle within %s", target, timeout)
	}
	return herdrcli.StatusUnknown, err
}

// faTimedOut is a wait whose deadline passed. look is why the last look at the
// terminal failed, when it did.
type faTimedOut struct{ look error }

func (e *faTimedOut) Error() string { return "deadline passed" }

// faDeadline is when a wait of this length ends; the zero time for a timeout of 0,
// which is no deadline (R8).
func faDeadline(timeout time.Duration) time.Time {
	if timeout <= 0 {
		return time.Time{}
	}
	return time.Now().Add(timeout)
}

// faResolve is runResolve for a caller that is about to wait: a look that failed
// says nothing about the agent, so it is made again, every so often, until by
// (the zero time: for as long as ctx lasts). Only the "gone" class is an answer
// (R19).
func (h *HC) faResolve(ctx context.Context, target string, every time.Duration, by time.Time) (Terminal, error) {
	for {
		t, err := h.runResolve(ctx, target)
		if err == nil || herdrcli.Code(err, CodeAgentGone) {
			return t, err
		}
		if !by.IsZero() && time.Now().Add(every).After(by) {
			return Terminal{}, err
		}
		select {
		case <-ctx.Done():
			return Terminal{}, ctx.Err()
		case <-time.After(every):
		}
	}
}

// faVerdict is what one look at a terminal decided. The zero value is "not yet".
type faVerdict struct {
	done  bool
	err   error         // ends the wait, with this error
	again time.Duration // when set, look again within this
}

// faSettle watches a terminal until judge is done with it, and returns it as last
// seen. It is "hc wait" to block and terminal.get to know: wait is what stops
// the loop spinning while an agent works, but its answer is not read (its status
// is a bare word where a terminal's is an object, and a check-in exits 0 with
// nothing decided), so the truth comes from the terminal itself every time.
//
// It fails with *faTimedOut at the deadline (the zero time: never), with the
// "gone" class when the terminal disappears, with ctx's error as soon as ctx
// ends, with judge's error, and when the terminal has ended without judge ever
// being done. A look that fails in any other way is not an end (R19): a wait can
// last hours, and the core restarting under it, or one slow answer, says nothing
// about the agent. It is made again until the deadline.
//
// last is the terminal as the caller last saw it.
func (h *HC) faSettle(ctx context.Context, last Terminal, deadline time.Time, judge func(Terminal, time.Time) faVerdict) (Terminal, error) {
	addr := last.Address
	for {
		looked := time.Now()
		chunk := runWaitChunk
		t, lookErr := h.faLook(ctx, addr, deadline)
		switch {
		case lookErr == nil:
			last = t
			v := judge(t, time.Now())
			if v.done || v.err != nil {
				return t, v.err
			}
			if !t.Live() {
				return t, fmt.Errorf("%s has finished: it cannot reach the status asked for", t.ID())
			}
			if v.again > 0 && v.again < chunk {
				chunk = v.again
			}
		case ctx.Err() != nil:
			return last, ctx.Err()
		case IsNotFound(lookErr):
			return last, GoneError(addr)
		}
		if !deadline.IsZero() {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return last, &faTimedOut{look: lookErr}
			}
			if remaining < chunk {
				chunk = remaining
			}
		}

		// After a failed look there is nothing to block on, only a pause.
		if lookErr == nil {
			looked = time.Now()
			wctx, cancel := context.WithTimeout(ctx, chunk+runWaitSlack)
			if !deadline.IsZero() && time.Now().Add(chunk+runWaitSlack).After(deadline) {
				// Never let hc hold the caller past its own deadline.
				cancel()
				wctx, cancel = context.WithDeadline(ctx, deadline)
			}
			_, werr := h.hcWait(wctx, "wait", addr, "--json", "--timeout", strconv.Itoa(runCeilSeconds(chunk)))
			cancel()
			if werr != nil {
				switch {
				case ctx.Err() != nil:
					return last, ctx.Err()
				case IsNotFound(werr):
					return last, GoneError(addr)
				}
				// Any other way hc wait can end (a check-in, the program's own exit
				// code, a deadline of ours) is only a reason to look again.
			}
		}

		pause := runWaitPoll - time.Since(looked)
		if !deadline.IsZero() {
			if left := time.Until(deadline); left < pause {
				pause = left
			}
		}
		if pause > 0 {
			select {
			case <-ctx.Done():
				return last, ctx.Err()
			case <-time.After(pause):
			}
		}
	}
}

// faLook reads the terminal once, under the usual call deadline and the wait's
// own, whichever is sooner: a look that hangs must not hold the caller past the
// deadline it gave.
func (h *HC) faLook(ctx context.Context, addr string, deadline time.Time) (Terminal, error) {
	if !deadline.IsZero() {
		if least := time.Now().Add(faLastLook); deadline.Before(least) {
			deadline = least
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, deadline)
		defer cancel()
	}
	return h.GetTerminal(ctx, addr)
}

// runCeilSeconds is d in whole seconds, rounded up, and at least 1: the least
// hc wait --timeout takes.
func runCeilSeconds(d time.Duration) int {
	s := int((d + time.Second - 1) / time.Second)
	if s < 1 {
		return 1
	}
	return s
}

// ------------------------------------------------- S3.8 read, S3.9 metadata

// AgentRead returns what "hc read" prints for the agent's terminal (S3.8): the
// screen as text. It is archived for humans and never read for the outcome.
func (h *HC) AgentRead(ctx context.Context, target string) (string, error) {
	addr, err := h.runAddress(ctx, target)
	if err != nil {
		return "", err
	}
	out, err := h.hc(ctx, "read", addr)
	if err != nil {
		if IsNotFound(err) {
			return "", GoneError(target)
		}
		return "", err
	}
	return string(out), nil
}

// ReportPaneMetadata labels a run's terminal (S3.9): the title as
// bermuda.title and the run's phase (the bermuda_phase token) as bermuda.state.
// An empty value is skipped, because setting a label to "" removes it.
func (h *HC) ReportPaneMetadata(ctx context.Context, paneID, source string, opts herdrcli.PaneMetadata) error {
	labels := map[string]string{}
	if opts.Title != "" {
		labels[LabelTitle] = opts.Title
	}
	if phase := opts.Tokens[runPhaseToken]; phase != "" {
		labels[LabelState] = phase
	}
	if len(labels) == 0 {
		return nil
	}
	addr, err := h.runAddress(ctx, paneID)
	if err != nil {
		return err
	}
	_, err = h.SetLabels(ctx, addr, labels)
	return err
}

// ------------------------------------------------------------- S3.10 closing

// TabClose ends a run's terminal and removes it (S3.10): "hc kill" then
// "hc rm", and only for a terminal that carries bermuda.run (or bermuda.owned,
// S4.1a). A terminal bermuda did not start is left alone and the error says so.
// One already gone is closed. An id that is not this backend's is refused
// without asking hc anything: it would read as "no such terminal" and so as
// closed, when nothing was.
func (h *HC) TabClose(ctx context.Context, tabID string) error {
	tabID = strings.TrimSpace(tabID)
	if !IsHCID(tabID) || TrimHCID(tabID) == "" {
		return fmt.Errorf("tab %q is not a terminal of the hc backend (ids look like hc:t7)", tabID)
	}
	return h.KillOwned(ctx, tabID)
}

// ------------------------------------------------------ S3.2b bermuda's space

// RunEnsureSpace makes sure the virtual space id exists in the bermuda-spaces
// document and returns it (S3.2b, S4.1). The document is
// {"spaces":{"<id>":{"label":..,"cwd":..,"created":..}}}, keyed by the full id,
// and "created" is an RFC 3339 UTC time. An entry that is already there is left
// exactly as it is; entries and keys it does not know are kept; two processes
// ensuring the same space at once end with one entry (DocUpdate retries on a
// version conflict).
//
// This is the minimal form of what s3 builds as the general virtual-space API
// in hc_spaces.go, here so a plain job has its own space before that exists.
func (h *HC) RunEnsureSpace(ctx context.Context, id, label, cwd string) (*herdrcli.Workspace, error) {
	id = strings.TrimSpace(id)
	if !IsVirtualSpaceID(id) {
		return nil, fmt.Errorf("%q is not a virtual space id (hc:vs-<slug>)", id)
	}
	// Outside the closure: DocUpdate may run it again after a conflict, and the
	// time must not change under it.
	created := time.Now().UTC().Format(time.RFC3339)
	var existing struct {
		Label string `json:"label"`
	}
	found := false
	_, err := h.DocUpdate(ctx, SpacesDocName, func(current json.RawMessage) (any, error) {
		found, existing.Label = false, ""
		top := map[string]json.RawMessage{}
		if c := bytes.TrimSpace(current); len(c) > 0 && string(c) != "null" {
			if err := json.Unmarshal(c, &top); err != nil {
				return nil, fmt.Errorf("%s document is not an object: %w", SpacesDocName, err)
			}
		}
		spaces := map[string]json.RawMessage{}
		if raw := bytes.TrimSpace(top["spaces"]); len(raw) > 0 && string(raw) != "null" {
			if err := json.Unmarshal(raw, &spaces); err != nil {
				return nil, fmt.Errorf("%s document: spaces is not an object: %w", SpacesDocName, err)
			}
		}
		if raw, ok := spaces[id]; ok {
			found = true
			_ = json.Unmarshal(raw, &existing)
			return nil, ErrDocUnchanged
		}
		entry, err := json.Marshal(map[string]string{"label": label, "cwd": cwd, "created": created})
		if err != nil {
			return nil, err
		}
		spaces[id] = entry
		raw, err := json.Marshal(spaces)
		if err != nil {
			return nil, err
		}
		top["spaces"] = raw
		return top, nil
	})
	if err != nil {
		return nil, fmt.Errorf("ensure space %s: %w", id, err)
	}
	if found && existing.Label != "" {
		label = existing.Label
	}
	return &herdrcli.Workspace{WorkspaceID: id, Label: label}, nil
}
