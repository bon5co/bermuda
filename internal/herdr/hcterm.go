package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// The labels bermuda puts on hc terminals. A label is how bermuda finds its own
// terminals again, and the only thing that stops it touching anyone else's.
const (
	LabelName   = "bermuda.name"   // the name an agent registered under (thread register)
	LabelSpace  = "bermuda.space"  // the workspace id the terminal belongs to
	LabelRun    = "bermuda.run"    // the run that launched the terminal
	LabelJob    = "bermuda.job"    // the job that run belongs to
	LabelAgent  = "bermuda.agent"  // the agent name the run was launched under
	LabelAnchor = "bermuda.anchor" // "1" on the terminal runs are parented to
	LabelBoard  = "bermuda.board"  // "1" on the board's own terminal
	LabelOwned  = "bermuda.owned"  // "1" on a non-run terminal bermuda created
	LabelTitle  = "bermuda.title"  // display title of a run's terminal
	LabelState  = "bermuda.state"  // display phase of a run's terminal
)

// maxParentHops bounds how far up a terminal's parent chain a space is looked
// for (S2.2c). Parents nest only a few deep; the bound is for a cycle.
const maxParentHops = 8

// Terminal is what hc reports about one terminal.
type Terminal struct {
	// Address is hc's id for it: t7.
	Address string `json:"address"`
	// Name is the terminal's hc name, unique among live terminals; "" when it has
	// none.
	Name string `json:"name"`
	CWD  string `json:"cwd"`
	// State is "live" or "finished".
	State string `json:"state"`
	Turn  int    `json:"turn"`
	// Parent is the address of the terminal that launched it, "" for none.
	Parent string            `json:"parent"`
	Labels map[string]string `json:"labels"`
	// Status is what the agent in it reports; nil for a terminal running no
	// agent.
	Status     *TerminalStatus `json:"status"`
	Foreground *struct {
		Name string   `json:"name"`
		CWD  string   `json:"cwd"`
		Argv []string `json:"argv"`
	} `json:"foreground"`
	// Reported is true once a program in the terminal has reported a status, and
	// stays true after it is gone: with a nil Status it says an agent was here and
	// has left (R28).
	Reported bool   `json:"reported"`
	ExitCode *int   `json:"exit_code"`
	Reason   string `json:"reason"`
	// Signal is the signal that ended the program, nil when none did. hc gives
	// such an end the reason "exited" and no exit code.
	Signal *int `json:"signal"`
}

// TerminalStatus is an agent's reported state: {"app":"claude-code","state":"idle"}.
type TerminalStatus struct {
	App   string `json:"app"`
	State string `json:"state"`
}

// Live reports whether the terminal is still running.
func (t Terminal) Live() bool { return t.State == "live" }

// Label is the value of a label, "" when it is not set.
func (t Terminal) Label(key string) string { return t.Labels[key] }

// ID is the terminal's id as bermuda hands it out: hc:t7.
func (t Terminal) ID() string { return HCID(t.Address) }

// Owned reports whether bermuda started the terminal: it carries a run label or
// the owned flag (S3.10, S4.1a). Nothing else may be killed.
func (t Terminal) Owned() bool {
	return t.Labels[LabelRun] != "" || t.Labels[LabelOwned] == "1"
}

// ListOpts narrows a terminal listing.
type ListOpts struct {
	// Labels keeps only terminals whose labels include every pair.
	Labels map[string]string
	// All includes finished terminals.
	All bool
}

// ListTerminals lists terminals, with their labels. hc ls --json omits labels;
// terminal.list over JSON-RPC carries them.
func (h *HC) ListTerminals(ctx context.Context, opts ListOpts) ([]Terminal, error) {
	params := map[string]any{}
	if len(opts.Labels) > 0 {
		params["labels"] = opts.Labels
	}
	if opts.All {
		params["all"] = true
	}
	var out struct {
		Terminals []Terminal `json:"terminals"`
	}
	if err := h.RPC(ctx, "terminal.list", params, &out); err != nil {
		return nil, err
	}
	return out.Terminals, nil
}

// GetTerminal reads one terminal by address (t7, hc:t7) or hc name. A terminal
// that does not exist is a *CallError of kind "not_found": see IsNotFound.
func (h *HC) GetTerminal(ctx context.Context, target string) (Terminal, error) {
	var t Terminal
	err := h.RPC(ctx, "terminal.get", map[string]any{"terminal": TrimHCID(target)}, &t)
	return t, err
}

// SetLabels sets labels on a terminal and returns it as it is afterwards. An
// empty value removes the label (hc: "key=" removes one).
func (h *HC) SetLabels(ctx context.Context, target string, labels map[string]string) (Terminal, error) {
	var t Terminal
	err := h.RPC(ctx, "terminal.label", map[string]any{"terminal": TrimHCID(target), "labels": labels}, &t)
	return t, err
}

// RemoveLabels removes labels from a terminal.
func (h *HC) RemoveLabels(ctx context.Context, target string, keys ...string) (Terminal, error) {
	labels := make(map[string]string, len(keys))
	for _, k := range keys {
		labels[k] = ""
	}
	return h.SetLabels(ctx, target, labels)
}

// SpaceRef is the space a terminal sits in.
type SpaceRef struct {
	// ID is the workspace id as bermuda hands it out: hc:<space id>, or
	// hc:vs-<slug> for a virtual space.
	ID string
	// Name is the display name when it is known without another lookup: always
	// for a space found in the layout document, never for one named by a label.
	Name string
	// Source is how it was found: "label", "doc", or either with "parent " in
	// front when it came from an ancestor.
	Source string
}

// SpaceFinder resolves the space of terminals (S2.2), reading the layout
// document at most once however many terminals it is asked about.
type SpaceFinder struct {
	h     *HC
	terms map[string]Terminal
	doc   *AppDoc
}

// NewSpaceFinder returns a finder that already knows the given terminals, so
// resolving a listed agent costs no terminal.get for it or for a listed parent.
func (h *HC) NewSpaceFinder(known []Terminal) *SpaceFinder {
	f := &SpaceFinder{h: h, terms: make(map[string]Terminal, len(known))}
	for _, t := range known {
		f.terms[t.Address] = t
	}
	return f
}

// SpaceOfTerminal finds the space one terminal is in. See SpaceFinder.Find.
func (h *HC) SpaceOfTerminal(ctx context.Context, target string) (SpaceRef, bool, error) {
	return h.NewSpaceFinder(nil).Find(ctx, target)
}

// Find returns the space a terminal is in, first match wins (S2.2):
//
//	(a) its label bermuda.space;
//	(b) the space whose tab tree holds it, in the layout document;
//	(c) the same two on its parent, then its parent's parent (at most 8 hops).
//
// found is false when nothing names a space, which is not an error: the
// terminal is simply in no space, and thread resolution falls back to global.
func (f *SpaceFinder) Find(ctx context.Context, target string) (SpaceRef, bool, error) {
	addr := TrimHCID(target)
	for hop := 0; hop <= maxParentHops; hop++ {
		term, err := f.terminal(ctx, addr)
		if IsNotFound(err) {
			return SpaceRef{}, false, nil
		}
		if err != nil {
			return SpaceRef{}, false, err
		}
		via := ""
		if hop > 0 {
			via = "parent "
		}
		if id := strings.TrimSpace(term.Labels[LabelSpace]); id != "" {
			return SpaceRef{ID: HCID(id), Source: via + "label"}, true, nil
		}
		doc, err := f.appDoc(ctx)
		if err != nil {
			return SpaceRef{}, false, err
		}
		if space, _, ok := doc.Locate(term.Address); ok {
			return SpaceRef{ID: HCID(space.ID), Name: space.DisplayName(), Source: via + "doc"}, true, nil
		}
		if term.Parent == "" {
			break
		}
		addr = TrimHCID(term.Parent)
	}
	return SpaceRef{}, false, nil
}

func (f *SpaceFinder) terminal(ctx context.Context, addr string) (Terminal, error) {
	if t, ok := f.terms[addr]; ok {
		return t, nil
	}
	t, err := f.h.GetTerminal(ctx, addr)
	if err != nil {
		return Terminal{}, err
	}
	f.terms[t.Address] = t
	return t, nil
}

func (f *SpaceFinder) appDoc(ctx context.Context) (AppDoc, error) {
	if f.doc != nil {
		return *f.doc, nil
	}
	doc, err := f.h.ReadAppDoc(ctx)
	if err != nil {
		return AppDoc{}, err
	}
	f.doc = &doc
	return doc, nil
}

// SendResult is hc's answer to a send that was typed.
//
// Status and Turn are how things stood when the text went in, not afterwards
// (measured on hc 0.1.23): Turn counts the turns that had ended by then, so the
// turn the text starts is Turn+1, and Status is "working" when the text was typed
// into an agent still busy with an earlier turn.
type SendResult struct {
	// Started is true when hc saw the program at work within a few seconds.
	Started bool            `json:"started"`
	Status  json.RawMessage `json:"status"`
	Turn    int             `json:"turn"`
	// faNotStarted is true when hc answered "started":false, that is, it watched
	// and saw no work begin. Started alone cannot say so: it is false for null too,
	// which is a program that reports no status, so nobody can tell (R19).
	faNotStarted bool
}

// faReadSendResult reads what "hc send" printed after it typed the text. An
// answer that cannot be read does not change that the text was typed.
func faReadSendResult(out []byte) SendResult {
	var raw struct {
		Started *bool           `json:"started"`
		Status  json.RawMessage `json:"status"`
		Turn    int             `json:"turn"`
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return SendResult{Started: true}
	}
	return SendResult{
		Started:      raw.Started != nil && *raw.Started,
		Status:       raw.Status,
		Turn:         raw.Turn,
		faNotStarted: raw.Started != nil && !*raw.Started,
	}
}

// faStatusWord is the status the program had when the text went in, "" when it
// reports none.
func (r SendResult) faStatusWord() string {
	var word string
	_ = json.Unmarshal(r.Status, &word)
	return word
}

// Send types text into a terminal with "hc send" and presses Enter (S2.7).
//
// A terminal that has only just started refuses with kind "unavailable" until
// its output settles, and nothing has been typed when it does. Send tries again
// every SendRetryEvery for up to SendRetryFor, and never spends more than
// SendTotal on one target, attempts included. The error from a send that never
// went through is the last attempt's *CallError, still of kind "unavailable".
//
// The text arrives as this process's own message: hc marks it with the terminal
// it came from when that is an agent's. faSendPrompt is the send that does not.
func (h *HC) Send(ctx context.Context, target, text string) (SendResult, error) {
	return h.faSend(ctx, target, text, faSendOpts{attempt: h.callTimeout(), total: h.sendTotal()})
}

// faSendPrompt types what the runner types: a job prompt, /clear, a resend. It is
// Send with two differences. The text arrives exactly as given (R13): hc is run
// without the caller's identity, because marked with a sender "/clear" is a
// sentence and not a command. And every attempt gets faSendDeadline (R20), one
// that starts at the very end of the retry window included, so a slow send is not
// cut after its text went in.
func (h *HC) faSendPrompt(ctx context.Context, target, text string) (SendResult, error) {
	attempt := h.faSendDeadline()
	return h.faSend(ctx, target, text, faSendOpts{
		attempt: attempt, total: h.sendRetryFor() + attempt, env: faAnonymousEnv(),
	})
}

// faSendOpts is what Send and faSendPrompt differ in.
type faSendOpts struct {
	attempt time.Duration // bound of one hc send
	total   time.Duration // bound of all of them together
	env     []string      // hc's environment; nil is this process's own
}

func (h *HC) faSend(ctx context.Context, target, text string, opts faSendOpts) (SendResult, error) {
	start := time.Now()
	total, retryFor, every := opts.total, h.sendRetryFor(), h.sendRetryEvery()
	var lastErr error
	for {
		remaining := total - time.Since(start)
		if remaining <= 0 {
			return SendResult{}, lastErr
		}
		deadline := opts.attempt
		if remaining < deadline {
			deadline = remaining
		}
		// "--" so text that starts with a dash is text, not an option: hc 0.1.23
		// answers "send t7 '- fix it'" with a usage error and types nothing.
		out, err := faRunEnv(ctx, opts.env, h.Bin, "", deadline, "send", TrimHCID(target), "--", text)
		if err == nil {
			return faReadSendResult(out), nil
		}
		lastErr = err
		if !IsKind(err, "unavailable") {
			return SendResult{}, err
		}
		// Another try is worth starting only if the retry window allows it and,
		// once the pause has passed, the total still leaves it a real budget.
		// Otherwise the attempt would be clamped to a few milliseconds, time
		// out, and hide the refusal that matters (S3.5 turns "unavailable" into
		// agent_prompt_stalled; "timeout" would not be).
		if elapsed := time.Since(start); elapsed+every > retryFor || elapsed+every+minSendAttempt > total {
			return SendResult{}, err
		}
		select {
		case <-ctx.Done():
			// Not the refusal: a cancelled send was not "nothing could be typed",
			// and the caller must not resend it as if it had stalled. The
			// refusal is in the text only, so IsKind(err, "unavailable") is false.
			return SendResult{}, fmt.Errorf("send to %s cancelled while it was unavailable (%v): %w", target, err, ctx.Err())
		case <-time.After(every):
		}
	}
}

// minSendAttempt is the least budget a retried send is started with: hc needs
// that long to answer even when healthy.
const minSendAttempt = 250 * time.Millisecond

// ErrNotOwned is returned by KillOwned for a terminal bermuda did not start.
var ErrNotOwned = errors.New("not a terminal bermuda started")

// ownedRemoveAttempts and ownedRemoveEvery bound the wait for a killed
// terminal to be removable.
const (
	ownedRemoveAttempts = 5
	ownedRemoveEvery    = 200 * time.Millisecond
)

// KillOwned ends a terminal and removes it, and only if bermuda started it: it
// must carry bermuda.run or bermuda.owned=1 (S3.10, S4.1a). Anything else
// returns ErrNotOwned and is left alone, whoever asked.
//
// It is safe to repeat: a terminal that is already gone, or already finished,
// is not an error.
func (h *HC) KillOwned(ctx context.Context, target string) error {
	addr := TrimHCID(target)
	term, err := h.GetTerminal(ctx, addr)
	if IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !term.Owned() {
		return fmt.Errorf("%s: %w", term.ID(), ErrNotOwned)
	}
	if term.Live() {
		// A terminal that ended between the get and the kill is what kill was
		// for. hc's schema lists only not_found and unavailable for terminal.kill;
		// "finished" is tolerated as well because the CLI documents it for end
		// commands and send reports it, and failing here would leave the
		// terminal listed forever.
		if _, err := h.hc(ctx, "kill", term.Address); err != nil && !IsNotFound(err) && !IsKind(err, "finished") {
			return err
		}
	}
	var lastErr error
	for attempt := 0; attempt < ownedRemoveAttempts; attempt++ {
		_, err := h.hc(ctx, "rm", term.Address)
		if err == nil || IsNotFound(err) {
			return nil
		}
		if !IsKind(err, "live") && !IsKind(err, "unavailable") {
			return err
		}
		lastErr = err
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(ownedRemoveEvery):
		}
	}
	return lastErr
}
