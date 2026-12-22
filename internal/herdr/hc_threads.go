package herdr

// Owner: s1 (threads on hc, S2.*). Everything thread delivery needs from herdr-core
// lives in this file; shared helpers (RPC, docs, labels, Send, the space finder)
// are F0's and are used as they are. Helper names here start with thr.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// ThrAgent is a live agent as thread delivery sees it (S2.5).
//
// It carries what herdrcli.Agent cannot: whether the name was registered
// (label bermuda.name) or is only the terminal's own hc name. Delivery needs the
// difference, because S2.6 lets only a registered name outrank the looser
// matches.
type ThrAgent struct {
	// ID is the terminal as bermuda hands it out: hc:t7.
	ID string
	// Registered is the label bermuda.name, "" when nothing registered one.
	Registered string
	// TermName is the terminal's hc name, "" when it has none.
	TermName string
	// CWD is where the agent is working now, not where its terminal was opened.
	CWD string
	// Space is the workspace id (hc:<space id>, hc:vs-<slug>), "" when the
	// terminal is in no space.
	Space string
	// App and State are what the agent reports: claude-code, working. Both are
	// "" for a terminal that only carries a registered name.
	App, State string
}

// Name is S2.5's name field: the registered name, else the terminal's hc name,
// else "".
func (a ThrAgent) Name() string {
	if a.Registered != "" {
		return a.Registered
	}
	return a.TermName
}

// thrIsAgent is S2.5: a live terminal that reports an agent status or carries a
// registered name, and is not the board's own terminal.
//
// Both labels outlive the program that put them there, so the status decides what
// they still mean:
//
//   - no status, but there was one (Reported): the agent has gone and what is left
//     is its shell, which would run whatever is typed into it. Nobody is there,
//     registered or not (R28);
//   - bermuda.board=1 under another program's status: the board was killed before
//     it could take the label off, and that program is somebody to talk to (R29).
func thrIsAgent(t Terminal) bool {
	if !t.Live() {
		return false
	}
	board := t.Labels[LabelBoard] == "1"
	if t.Status == nil {
		return !t.Reported && !board && t.Labels[LabelName] != ""
	}
	return !board || !herdrcli.IsBoardAgent(t.Status.App)
}

// fdCWD is where the program in a terminal is working (R30): the foreground
// program's directory when hc reports one. The terminal's own cwd is the folder it
// was launched in and never changes, so it is only the answer when there is no
// better one.
func fdCWD(t Terminal) string {
	if t.Foreground != nil && t.Foreground.CWD != "" {
		return t.Foreground.CWD
	}
	return t.CWD
}

// thrAgentState maps hc's status.state onto the agent states bermuda knows; a
// terminal reporting none is unknown.
func thrAgentState(state string) herdrcli.AgentStatus {
	switch st := herdrcli.AgentStatus(state); st {
	case herdrcli.StatusIdle, herdrcli.StatusWorking, herdrcli.StatusBlocked, herdrcli.StatusDone:
		return st
	}
	return herdrcli.StatusUnknown
}

// ThrLive lists the live agents (S2.5), each with its space (S2.2). The layout
// document is read at most once however many agents there are, and a listed
// terminal's parent costs no lookup when the parent is listed too.
//
// Any failure of hc fails the whole list: an agent missing from it is one nobody
// can reach, and the caller has to say so rather than report "nobody live".
func (h *HC) ThrLive(ctx context.Context) ([]ThrAgent, error) {
	terms, err := h.ListTerminals(ctx, ListOpts{})
	if err != nil {
		return nil, err
	}
	finder := h.NewSpaceFinder(terms)
	var out []ThrAgent
	for _, t := range terms {
		if !thrIsAgent(t) {
			continue
		}
		a := ThrAgent{ID: t.ID(), Registered: t.Labels[LabelName], TermName: t.Name, CWD: fdCWD(t)}
		if t.Status != nil {
			a.App, a.State = t.Status.App, t.Status.State
		}
		ref, found, err := finder.Find(ctx, t.Address)
		if err != nil {
			return nil, err
		}
		if found {
			a.Space = ref.ID
		}
		out = append(out, a)
	}
	return out, nil
}

// AgentList lists live agents (S2.5).
func (h *HC) AgentList(ctx context.Context) ([]herdrcli.Agent, error) {
	live, err := h.ThrLive(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]herdrcli.Agent, 0, len(live))
	for _, a := range live {
		out = append(out, herdrcli.Agent{
			Name:        a.Name(),
			Agent:       a.App,
			AgentStatus: thrAgentState(a.State),
			PaneID:      a.ID,
			TabID:       a.ID,
			WorkspaceID: a.Space,
			CWD:         a.CWD,
		})
	}
	return out, nil
}

// ThrNotDelivered is a message that could not be typed into a terminal (S2.7). It
// reads "not delivered: <message>", where message is hc's own, and still unwraps
// to the call error, so a caller can tell what kind of refusal it was.
type ThrNotDelivered struct {
	// Message is hc's error message, or the error's text when hc gave none.
	Message string
	Err     error
}

func (e *ThrNotDelivered) Error() string { return "not delivered: " + e.Message }
func (e *ThrNotDelivered) Unwrap() error { return e.Err }

func thrNotDelivered(err error) error {
	msg := err.Error()
	var ce *CallError
	if errors.As(err, &ce) && ce.Message != "" {
		msg = ce.Message
	}
	return &ThrNotDelivered{Message: msg, Err: err}
}

// thrTarget turns what a caller holds into what hc is addressed with. An hc:tN
// id is the address itself. Anything else is a bermuda agent name (S3.2): a live
// terminal labelled bermuda.agent=<name> first, and failing that whatever hc
// itself makes of it, which is an address or a terminal name.
func (h *HC) thrTarget(ctx context.Context, target string) (string, error) {
	target = strings.TrimSpace(target)
	if IsHCID(target) {
		return TrimHCID(target), nil
	}
	terms, err := h.ListTerminals(ctx, ListOpts{Labels: map[string]string{LabelAgent: target}})
	if err != nil {
		return "", err
	}
	for _, t := range terms {
		if t.Live() {
			return t.Address, nil
		}
	}
	return target, nil
}

// AgentNotify types a thread message into an agent and presses Enter (S2.7).
//
// A terminal that has only just started refuses with kind "unavailable", and
// Send retries that every second for up to 15 s, never spending more than 20 s on
// one target. A target that still fails comes back as a *ThrNotDelivered, whose
// message is the one hc gave.
func (h *HC) AgentNotify(ctx context.Context, target, text string) error {
	// R7: the 20 s per target is one deadline for the whole delivery. Send
	// already clamps every attempt to what is left of its own clock, so an
	// attempt in flight at the cap is cancelled and no new one starts; what it
	// cannot see is the lookup of a name target before it (an hc:tN id costs
	// none). That lookup runs under the same cap, and Send gets what is left.
	total := h.sendTotal()
	start := time.Now()
	lookup, cancel := context.WithTimeout(ctx, total)
	addr, err := h.thrTarget(lookup, target)
	if err == nil && h.fdAgentLeft(lookup, addr) {
		err = GoneError(HCID(addr))
	}
	cancel()
	if err != nil {
		return thrNotDelivered(err)
	}
	left := total - time.Since(start)
	if left <= 0 {
		// Not handed to Send: a zero total there means the default, a fresh 20 s.
		return thrNotDelivered(&CallError{Cmd: "hc send", Kind: "timeout",
			Message: fmt.Sprintf("the %s per target was used up looking up %s", total, strings.TrimSpace(target)),
			Err:     context.DeadlineExceeded, ExitCode: -1})
	}
	capped := *h
	capped.SendTotal = left
	if _, err := capped.Send(ctx, addr, text); err != nil {
		return thrNotDelivered(err)
	}
	return nil
}

// fdAgentLeft reports whether the agent of a terminal has gone and left its shell
// (R28). The list a target was picked from can be a minute old by the time its turn
// comes, since every target before it may take 20 s, and a shell runs what is typed
// into it. A terminal that cannot be read is left to the send, which says why.
func (h *HC) fdAgentLeft(ctx context.Context, addr string) bool {
	t, err := h.GetTerminal(ctx, addr)
	return err == nil && t.Live() && t.Status == nil && t.Reported
}

// AgentRename registers the speaker's name: label bermuda.name on the terminal
// (S2.4).
//
// A name is one agent's. One that a different live agent holds is refused with
// FdCodeNameTaken, as herdr itself does (R31). A holder that is no longer live does
// not block it, and loses the label: left on, it would make a second @name out of
// the next agent started in that shell.
func (h *HC) AgentRename(ctx context.Context, target, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("a registered name cannot be empty: use clear to remove it")
	}
	addr, err := h.thrTarget(ctx, target)
	if err != nil {
		return err
	}
	left, err := h.fdNameFree(ctx, addr, name)
	if err != nil {
		return err
	}
	if _, err = h.SetLabels(ctx, addr, map[string]string{LabelName: name}); err != nil {
		return err
	}
	for _, old := range left {
		_, _ = h.RemoveLabels(ctx, old, LabelName)
	}
	return nil
}

// fdNameFree checks that no live agent but the one at addr is registered under
// name, and returns the terminals that still carry it with no agent in them.
//
// Names compare without case, because that is how a mention finds them: with "Ada"
// and "ada" both registered, @ada is typed into both.
//
// Failing to ask is an error, not a free name. The exception is a core that does
// not know terminal.list: it cannot name a live agent to anybody, so there is none
// to protect.
func (h *HC) fdNameFree(ctx context.Context, addr, name string) (left []string, err error) {
	terms, err := h.ListTerminals(ctx, ListOpts{})
	if IsKind(err, "unknown_method") {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not check whether the name %s is free: %w", name, err)
	}
	for _, t := range terms {
		if t.Address == addr || !strings.EqualFold(strings.TrimSpace(t.Labels[LabelName]), name) {
			continue
		}
		if thrIsAgent(t) {
			return nil, FdNameTakenError(name, t.ID())
		}
		left = append(left, t.Address)
	}
	return left, nil
}

// AgentClearName removes the speaker's name: "bermuda.name=" (S2.4).
func (h *HC) AgentClearName(ctx context.Context, target string) error {
	addr, err := h.thrTarget(ctx, target)
	if err != nil {
		return err
	}
	_, err = h.RemoveLabels(ctx, addr, LabelName)
	return err
}

// thrPaneList lists live terminals as panes, for every id but a virtual space's.
// workspaceID, when given, keeps the terminals in that space.
func (h *HC) thrPaneList(ctx context.Context, workspaceID string) ([]herdrcli.Pane, error) {
	terms, err := h.ListTerminals(ctx, ListOpts{})
	if err != nil {
		return nil, err
	}
	want := HCID(workspaceID)
	finder := h.NewSpaceFinder(terms)
	var out []herdrcli.Pane
	for _, t := range terms {
		if !t.Live() {
			continue
		}
		space := ""
		ref, found, err := finder.Find(ctx, t.Address)
		if err != nil {
			return nil, err
		}
		if found {
			space = ref.ID
		}
		if want != "" && space != want {
			continue
		}
		state := ""
		if t.Status != nil {
			state = t.Status.State
		}
		out = append(out, herdrcli.Pane{
			PaneID:      t.ID(),
			TabID:       t.ID(),
			WorkspaceID: space,
			AgentStatus: thrAgentState(state),
			CWD:         fdCWD(t),
			Label:       t.Name,
		})
	}
	return out, nil
}

// thrWorkspaceOf turns a space of the layout document into a Workspace.
func thrWorkspaceOf(s DocSpace) herdrcli.Workspace {
	return herdrcli.Workspace{WorkspaceID: HCID(s.ID), Label: s.DisplayName()}
}

// thrWorkspaceGet looks up a real (herdr-app) space.
func (h *HC) thrWorkspaceGet(ctx context.Context, workspaceID string) (*herdrcli.Workspace, error) {
	doc, err := h.ReadAppDoc(ctx)
	if err != nil {
		return nil, err
	}
	want := TrimHCID(workspaceID)
	for _, s := range doc.Spaces {
		if want != "" && s.ID == want {
			w := thrWorkspaceOf(s)
			return &w, nil
		}
	}
	return nil, WorkspaceGoneError(workspaceID)
}

// thrWorkspaceList lists the spaces in herdr-app's layout (S2.3). The virtual
// ones are the other half of WorkspaceList and not this method's.
func (h *HC) thrWorkspaceList(ctx context.Context) ([]herdrcli.Workspace, error) {
	doc, err := h.ReadAppDoc(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]herdrcli.Workspace, 0, len(doc.Spaces))
	for _, s := range doc.Spaces {
		out = append(out, thrWorkspaceOf(s))
	}
	return out, nil
}

// thrVirtualSpaces reads bermuda's record of its virtual spaces (S4.1), which
// s3 writes: {"spaces":{"hc:vs-<slug>":{"label":..,"cwd":..,"created":..}}}, keyed
// by the full id. A document nobody has written is no virtual spaces.
func (h *HC) thrVirtualSpaces(ctx context.Context) ([]herdrcli.Workspace, error) {
	doc, err := h.DocGet(ctx, SpacesDocName)
	if err != nil {
		return nil, err
	}
	if len(doc.Value) == 0 || string(doc.Value) == "null" {
		return nil, nil
	}
	var body struct {
		Spaces map[string]struct {
			Label string `json:"label"`
		} `json:"spaces"`
	}
	if err := json.Unmarshal(doc.Value, &body); err != nil {
		return nil, fmt.Errorf("decode %s document: %w", SpacesDocName, err)
	}
	ids := make([]string, 0, len(body.Spaces))
	for id := range body.Spaces {
		if IsVirtualSpaceID(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	out := make([]herdrcli.Workspace, 0, len(ids))
	for _, id := range ids {
		out = append(out, herdrcli.Workspace{WorkspaceID: id, Label: body.Spaces[id].Label})
	}
	return out, nil
}

// ThrSpaces is every space that exists, as the daemon's thread sync needs it.
type ThrSpaces struct {
	// Real are the spaces of herdr-app's layout document; Virtual are bermuda's
	// own, from the bermuda-spaces document. Both are in hc:... id form.
	Real, Virtual []herdrcli.Workspace
	// CanClose says whether the list is complete enough to close the thread of a
	// space that is not in it (S2.10): herdr-app's document was read and held at
	// least one space, and so was the bermuda-spaces one. A list that is not
	// complete may still be used to open threads, never to close them.
	CanClose bool
	// FxCanCloseReal says the real spaces alone are complete enough to close
	// the thread of a real space that is not among them (R3): herdr-app's
	// document was read and held at least one space. It stays true when the
	// bermuda-spaces record could not be read; threads of virtual spaces are
	// then left alone, never closed from this list. CanClose implies it.
	FxCanCloseReal bool
}

// All is the real spaces followed by the virtual ones.
func (s ThrSpaces) All() []herdrcli.Workspace {
	return append(append([]herdrcli.Workspace{}, s.Real...), s.Virtual...)
}

// IDs are the ids of All.
func (s ThrSpaces) IDs() []string {
	all := s.All()
	ids := make([]string, 0, len(all))
	for _, w := range all {
		ids = append(ids, w.WorkspaceID)
	}
	return ids
}

// ThrLiveSpaces reads the live set for the daemon's thread sync (S2.10): every
// space in the herdr-app document plus every virtual space in bermuda-spaces.
//
// A failure to read herdr-app's document is the call's error. A failure to read
// bermuda-spaces is not: the real spaces are returned and CanClose is false,
// because a live set without its virtual half would close the threads of spaces
// that exist. The real spaces are still complete, so FxCanCloseReal holds and the
// caller may close the threads of real spaces that vanished (R3), never a virtual
// space's.
func (h *HC) ThrLiveSpaces(ctx context.Context) (ThrSpaces, error) {
	real, err := h.thrWorkspaceList(ctx)
	if err != nil {
		return ThrSpaces{}, err
	}
	out := ThrSpaces{Real: real, FxCanCloseReal: len(real) >= 1}
	virtual, err := h.thrVirtualSpaces(ctx)
	if err != nil {
		return out, nil
	}
	out.Virtual = virtual
	out.CanClose = out.FxCanCloseReal
	return out, nil
}

// ThrCurrentSpace is the space a terminal sits in, and its display name (S2.2,
// S2.3). found is false, with no error, when the terminal is in no space: the
// caller falls back to the global thread.
//
// The name is "" when it cannot be had; it only names a thread at creation, so
// losing it costs a readable id and nothing else.
func (h *HC) ThrCurrentSpace(ctx context.Context, terminal string) (id, label string, err error) {
	finder := h.NewSpaceFinder(nil)
	ref, found, err := finder.Find(ctx, terminal)
	if err != nil || !found {
		return "", "", err
	}
	if ref.Name != "" {
		return ref.ID, ref.Name, nil
	}
	// Named by a label, so the layout or the virtual-space record has to say what
	// the space is called.
	if IsVirtualSpaceID(ref.ID) {
		if spaces, verr := h.thrVirtualSpaces(ctx); verr == nil {
			for _, w := range spaces {
				if w.WorkspaceID == ref.ID {
					return ref.ID, w.Label, nil
				}
			}
		}
		return ref.ID, "", nil
	}
	if doc, derr := finder.appDoc(ctx); derr == nil {
		for _, s := range doc.Spaces {
			if HCID(s.ID) == ref.ID {
				return ref.ID, s.DisplayName(), nil
			}
		}
	}
	return ref.ID, "", nil
}
