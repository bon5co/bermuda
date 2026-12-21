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
)

// runPhaseToken is the pane token the runner puts the run's phase in
// (runner.tagPane). The hc backend turns it into the bermuda.state label.
const runPhaseToken = "bermuda_phase"

// RunBermudaSpaceID is the id of bermuda's own space under hc (S3.2b): the
// virtual space plain jobs run in, in place of the window space the TUI backend
// creates.
const RunBermudaSpaceID = VirtualSpacePrefix + "bermuda"

// ---------------------------------------------------------------- S3.1 launch

// Launch starts a run's agent headless with "hc run --bg" (S3.1, S3.4).
//
// One call starts the program; nothing is typed into a shell, and no window is
// needed. The terminal carries bermuda.run, bermuda.job and bermuda.agent
// labels (and bermuda.space when the run has a workspace, S3.2a), takes the
// run's agent name as its hc name (S3.2), and is parented to the board's
// terminal when one is open (S3.3) so it shows under it in herdr-app.
//
// The agent is not waited for: the first prompt is delivered by AgentPrompt,
// which retries a send to a terminal that is still starting (S2.7).
//
// A *Launched comes back only when a terminal exists. Every failure of "hc run"
// is "create tab: ..." with a nil Launched: a name already held by a live
// terminal (S3.2) is one of them, and nothing is renamed or retried.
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
		return nil, fmt.Errorf("create tab: %w", err)
	}
	var started struct {
		Address string `json:"address"`
	}
	if jerr := json.Unmarshal(bytes.TrimSpace(out), &started); jerr != nil || started.Address == "" {
		// hc said it ran the program but not where. The name is what it was
		// started under, so look it up rather than leave a terminal nobody can
		// close.
		t, gerr := h.GetTerminal(ctx, spec.AgentName)
		if gerr != nil {
			return nil, fmt.Errorf("create tab: hc run answered without a terminal address (%s): %w", runDescribeOutput(out), gerr)
		}
		started.Address = t.Address
	}
	id := HCID(started.Address)
	return &Launched{PaneID: id, TabID: id}, nil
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
//	    [--label bermuda.space=..] [--parent <anchor>] -- env K=V... <kind> <args>
//
// The environment is sorted so the same spec always makes the same command.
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
	args = append(args, spec.Kind)
	return append(args, spec.AgentArgs...)
}

// runAnchor is the address of the live terminal labelled bermuda.anchor=1, or
// "" when there is none or hc could not say (S3.3, S3.11). With several, the
// lowest address wins, so the choice is the same on every call.
func (h *HC) runAnchor(ctx context.Context) string {
	terms, err := h.ListTerminals(ctx, ListOpts{Labels: map[string]string{LabelAnchor: "1"}})
	if err != nil {
		return ""
	}
	var live []string
	for _, t := range terms {
		if t.Live() && t.Address != "" {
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
func runStatusOf(t Terminal) herdrcli.AgentStatus {
	if !t.Live() {
		return herdrcli.StatusDone
	}
	if t.Status == nil {
		return herdrcli.StatusUnknown
	}
	switch t.Status.State {
	case "idle":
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
	if a.Agent == "" && t.Foreground != nil {
		a.Agent = t.Foreground.Name
	}
	return a
}

// ---------------------------------------------------- S3.5 / S3.7 prompt, wait

// AgentPrompt submits a prompt and waits for the turn to settle (S3.5).
//
// It records the terminal's turn T, types the prompt with the S2.7 send rule,
// and then waits until the turn is past T and the status is idle, done or
// blocked, returning that status. Past T because "hc wait" answers idle at turn
// 0 for an agent that has been launched but has not begun its task (spec
// section 0): for the first prompt of a fresh agent that is "settled only when
// turn >= 1".
//
// timeout is how long the agent may take once the prompt is typed; 0 means only
// ctx bounds it. When it passes the error is *herdrcli.Error{Code:"timeout"}
// and the status returned is the last one seen, which is what the runner needs
// to tell a blocked agent from a slow one. When retries of "unavailable" end
// without the text having been typed the error is Code "agent_prompt_stalled",
// which the runner answers by sending again. A send that failed any other way,
// or was cancelled, is passed on as it is.
func (h *HC) AgentPrompt(ctx context.Context, target, text string, timeout time.Duration) (herdrcli.AgentStatus, error) {
	t, err := h.runResolve(ctx, target)
	if err != nil {
		return herdrcli.StatusUnknown, err
	}
	before := t.Turn
	if _, err := h.Send(ctx, t.Address, text); err != nil {
		if IsKind(err, "unavailable") {
			return herdrcli.StatusUnknown, PromptStalledError("%s is not accepting input, nothing was typed: %v", target, err)
		}
		return herdrcli.StatusUnknown, err
	}
	last, err := h.runSettle(ctx, t.Address, timeout, func(t Terminal) bool {
		// A terminal that has ended settles whatever its turn: nothing more can
		// happen in it.
		return !t.Live() || (t.Turn > before && runSettled(runStatusOf(t)))
	})
	return runOutcome(target, timeout, last, err)
}

// AgentWait waits until the agent's status is one of until, or one of idle,
// done and blocked when none is given (S3.7), honouring timeout (0: only ctx).
// A terminal that has ended counts as done; one that ended while the caller
// waited for something else is an error, since it can never get there.
func (h *HC) AgentWait(ctx context.Context, target string, timeout time.Duration, until ...herdrcli.AgentStatus) error {
	t, err := h.runResolve(ctx, target)
	if err != nil {
		return err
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
	last, err := h.runSettle(ctx, t.Address, timeout, func(t Terminal) bool { return want(runStatusOf(t)) })
	_, err = runOutcome(target, timeout, last, err)
	return err
}

// runOutcome words what runSettle ended with. A timeout carries the last status
// seen; every other failure carries none.
func runOutcome(target string, timeout time.Duration, last Terminal, err error) (herdrcli.AgentStatus, error) {
	switch {
	case err == nil:
		return runStatusOf(last), nil
	case errors.Is(err, errRunTimedOut):
		return runStatusOf(last), TimeoutError("%s did not settle within %s", target, timeout)
	}
	return herdrcli.StatusUnknown, err
}

var errRunTimedOut = errors.New("deadline passed")

// runSettle watches a terminal until done reports true, and returns it as last
// seen. It is "hc wait" to block and terminal.get to know: wait is what stops
// the loop spinning while an agent works, but its answer is not read (its status
// is a bare word where a terminal's is an object, and a check-in exits 0 with
// nothing decided), so the truth comes from the terminal itself every time.
//
// It fails with errRunTimedOut at the deadline (timeout 0: never), with the
// "gone" class when the terminal disappears, with ctx's error when ctx ends,
// and when the terminal has ended without done ever becoming true.
func (h *HC) runSettle(ctx context.Context, addr string, timeout time.Duration, done func(Terminal) bool) (Terminal, error) {
	var deadline time.Time
	if timeout > 0 {
		deadline = time.Now().Add(timeout)
	}
	var last Terminal
	for {
		t, err := h.GetTerminal(ctx, addr)
		if err != nil {
			if IsNotFound(err) {
				return last, GoneError(addr)
			}
			return last, err
		}
		last = t
		if done(t) {
			return t, nil
		}
		if !t.Live() {
			return t, fmt.Errorf("%s has finished: it cannot reach the status asked for", t.ID())
		}
		chunk := runWaitChunk
		if !deadline.IsZero() {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return t, errRunTimedOut
			}
			if remaining < chunk {
				chunk = remaining
			}
		}

		started := time.Now()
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

		pause := runWaitPoll - time.Since(started)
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
