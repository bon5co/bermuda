package herdr

// Owner: s3 (flow spaces, reconcile, tab title on hc, S4.*).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// A virtual space (S4.1) is bermuda's own grouping of terminals: it has no
// place in herdr-app's layout, so the only record of it is the core document
// "bermuda-spaces",
//
//	{"spaces":{"hc:vs-<slug>":{"label":..,"cwd":..,"created":..}}}
//
// and the terminals that carry the label bermuda.space=<id>. Entries are kept as
// raw JSON: a field this code does not know (another writer's, a later version's)
// survives every rewrite of the entry it sits in.

// spcMaxSlug bounds the slug of a new space id, so a long flow name cannot make
// an id nobody can read.
const spcMaxSlug = 40

// spcDecode splits the bermuda-spaces document into its top-level object and
// its "spaces" object. An empty document is two empty maps.
func spcDecode(current json.RawMessage) (top, spaces map[string]json.RawMessage, err error) {
	top, spaces = map[string]json.RawMessage{}, map[string]json.RawMessage{}
	if c := bytes.TrimSpace(current); len(c) > 0 && string(c) != "null" {
		if err := json.Unmarshal(c, &top); err != nil {
			return nil, nil, fmt.Errorf("%s document is not an object: %w", SpacesDocName, err)
		}
	}
	if raw := bytes.TrimSpace(top["spaces"]); len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &spaces); err != nil {
			return nil, nil, fmt.Errorf("%s document: spaces is not an object: %w", SpacesDocName, err)
		}
	}
	return top, spaces, nil
}

// spcEncode is the document spcDecode took apart, with spaces put back.
func spcEncode(top, spaces map[string]json.RawMessage) (any, error) {
	raw, err := json.Marshal(spaces)
	if err != nil {
		return nil, err
	}
	top["spaces"] = raw
	return top, nil
}

// spcLabelOf is the label of one entry, "" when it has none or is unreadable.
func spcLabelOf(raw json.RawMessage) string {
	var e struct {
		Label string `json:"label"`
	}
	_ = json.Unmarshal(raw, &e)
	return e.Label
}

// spcFreeID is the id for a new space: hc:vs-<slug>, or the first of
// hc:vs-<slug>-2, -3, ... that no entry holds. Two flow runs with the same label
// are two spaces, as two TUI workspaces would be: sharing one id would put the
// steps of one run into the other's room and close it from under it.
func spcFreeID(spaces map[string]json.RawMessage, slug string) string {
	base := VirtualSpaceID(slug)
	if _, taken := spaces[base]; !taken {
		return base
	}
	for n := 2; ; n++ {
		id := base + "-" + strconv.Itoa(n)
		if _, taken := spaces[id]; !taken {
			return id
		}
	}
}

// spcSlug is Slug, bounded.
//
// A flow run's space is called FLOWS:<flow id>:<random>, and the random part is
// the only thing that tells two runs of one flow apart (R25). So what follows the
// last colon is kept whole and the rest is cut: were it cut instead, every run of a
// flow with a long name would get the same id once the space before it had closed,
// and closing an old run's space would end a new run's. A label with no short last
// part has nothing to protect and is cut at the end.
func spcSlug(label string) string {
	s := Slug(label)
	if len(s) <= spcMaxSlug {
		return s
	}
	if i := strings.LastIndex(label, ":"); i >= 0 {
		if tail := Slug(label[i+1:]); len(tail) < spcMaxSlug/2 {
			return strings.TrimRight(Slug(label[:i])[:spcMaxSlug-len(tail)-1], "-") + "-" + tail
		}
	}
	return strings.TrimRight(s[:spcMaxSlug], "-")
}

// spcShell is the program a space's root terminal runs: the user's shell.
func spcShell() string {
	if sh := strings.TrimSpace(os.Getenv("SHELL")); strings.HasPrefix(sh, "/") {
		return sh
	}
	return "/bin/sh"
}

// WorkspaceCreate creates a virtual space (S4.1, S4.2): an entry in the
// bermuda-spaces document, and a root terminal in it.
//
// The id is hc:vs-<slug of label>, made unique (spcFreeID). The root terminal is
// the counterpart of the tab a TUI workspace is born with: an owned shell in cwd
// with env, labelled with the space (S4.1a). It is cosmetic, since every step
// opens a terminal of its own, so a root terminal that cannot be started leaves
// the space created and the returned pane nil; callers already treat a nil root
// as "none to reap".
func (h *HC) WorkspaceCreate(ctx context.Context, label, cwd string, env map[string]string) (*herdrcli.Workspace, *herdrcli.Pane, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return nil, nil, errors.New("create workspace: no label")
	}
	// Outside the closure: DocUpdate may run it again after a conflict, and the
	// time must not change under it.
	created := time.Now().UTC().Format(time.RFC3339)
	var id string
	_, err := h.DocUpdate(ctx, SpacesDocName, func(current json.RawMessage) (any, error) {
		top, spaces, err := spcDecode(current)
		if err != nil {
			return nil, err
		}
		id = spcFreeID(spaces, spcSlug(label))
		entry, err := json.Marshal(map[string]string{"label": label, "cwd": cwd, "created": created})
		if err != nil {
			return nil, err
		}
		spaces[id] = entry
		return spcEncode(top, spaces)
	})
	if err != nil {
		return nil, nil, fmt.Errorf("create workspace: %w", err)
	}
	ws := &herdrcli.Workspace{WorkspaceID: id, Label: label}
	root, err := h.spcStartTerminal(ctx, id, "", cwd, env)
	if err != nil {
		return ws, nil, nil
	}
	ws.ActiveTabID = root.TabID
	return ws, root, nil
}

// spcStartTerminal starts an owned shell in a virtual space: headless, outliving
// whoever asked, no notification, labelled bermuda.space and bermuda.owned=1
// (S4.1a) and, when it has a title, bermuda.title. Nothing is typed into it.
func (h *HC) spcStartTerminal(ctx context.Context, spaceID, title, cwd string, env map[string]string) (*herdrcli.Pane, error) {
	args := []string{"run", "--bg", "--outlive-parent", "--no-notify"}
	if cwd != "" {
		args = append(args, "--cwd", cwd)
	}
	args = append(args, "--label", LabelSpace+"="+spaceID, "--label", LabelOwned+"=1")
	if title = strings.TrimSpace(title); title != "" {
		args = append(args, "--label", LabelTitle+"="+title)
	}
	args = append(args, "--")
	if len(env) > 0 {
		keys := make([]string, 0, len(env))
		for k := range env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		args = append(args, "env")
		for _, k := range keys {
			args = append(args, k+"="+env[k])
		}
	}
	args = append(args, spcShell())
	out, err := h.hc(ctx, args...)
	if err != nil {
		return nil, err
	}
	var started struct {
		Address string `json:"address"`
	}
	if jerr := json.Unmarshal(bytes.TrimSpace(out), &started); jerr != nil || started.Address == "" {
		// A terminal bermuda cannot address it could never close.
		return nil, fmt.Errorf("hc run answered without a terminal address (%s)", runDescribeOutput(out))
	}
	id := HCID(started.Address)
	return &herdrcli.Pane{
		PaneID: id, TabID: id, WorkspaceID: spaceID,
		AgentStatus: herdrcli.StatusUnknown, CWD: cwd, Label: title,
	}, nil
}

// spcReadEntry is one space's entry, or the "no such workspace" class.
func (h *HC) spcReadEntry(ctx context.Context, id string) (json.RawMessage, error) {
	if !IsVirtualSpaceID(id) {
		return nil, WorkspaceGoneError(id)
	}
	doc, err := h.DocGet(ctx, SpacesDocName)
	if err != nil {
		return nil, err
	}
	_, spaces, err := spcDecode(doc.Value)
	if err != nil {
		return nil, err
	}
	raw, ok := spaces[id]
	if !ok {
		return nil, WorkspaceGoneError(id)
	}
	return raw, nil
}

// spcWorkspaceGet looks up a virtual space (S4.2). An id the document does not
// hold is the "no such workspace" class (herdrcli.Error, Code workspace_not_found).
func (h *HC) spcWorkspaceGet(ctx context.Context, workspaceID string) (*herdrcli.Workspace, error) {
	raw, err := h.spcReadEntry(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	return &herdrcli.Workspace{WorkspaceID: workspaceID, Label: spcLabelOf(raw)}, nil
}

// spcWorkspaceList lists every virtual space, by id (S2.10, S4.1). Keys that are
// not virtual-space ids are not spaces of this backend and are skipped.
func (h *HC) spcWorkspaceList(ctx context.Context) ([]herdrcli.Workspace, error) {
	doc, err := h.DocGet(ctx, SpacesDocName)
	if err != nil {
		return nil, err
	}
	_, spaces, err := spcDecode(doc.Value)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(spaces))
	for id := range spaces {
		if IsVirtualSpaceID(id) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	out := make([]herdrcli.Workspace, 0, len(ids))
	for _, id := range ids {
		out = append(out, herdrcli.Workspace{WorkspaceID: id, Label: spcLabelOf(spaces[id])})
	}
	return out, nil
}

// WorkspaceRename relabels a virtual space (S4.2, S4.4): only the "label" of its
// entry changes; terminals, cwd, created and unknown fields stay. Parking uses
// it with the same text as on the TUI path, since the caller composes the label.
func (h *HC) WorkspaceRename(ctx context.Context, workspaceID, label string) error {
	label = strings.TrimSpace(label)
	if label == "" {
		return errors.New("rename workspace: no label")
	}
	if !IsVirtualSpaceID(workspaceID) {
		return WorkspaceGoneError(workspaceID)
	}
	found := false
	_, err := h.DocUpdate(ctx, SpacesDocName, func(current json.RawMessage) (any, error) {
		found = false
		top, spaces, err := spcDecode(current)
		if err != nil {
			return nil, err
		}
		raw, ok := spaces[workspaceID]
		if !ok {
			return nil, ErrDocUnchanged
		}
		found = true
		entry := map[string]json.RawMessage{}
		if err := json.Unmarshal(raw, &entry); err != nil {
			entry = map[string]json.RawMessage{}
		}
		l, _ := json.Marshal(label)
		entry["label"] = l
		spaces[workspaceID], err = json.Marshal(entry)
		if err != nil {
			return nil, err
		}
		return spcEncode(top, spaces)
	})
	if err != nil {
		return fmt.Errorf("rename workspace %s: %w", workspaceID, err)
	}
	if !found {
		return WorkspaceGoneError(workspaceID)
	}
	return nil
}

// WorkspaceClose closes a virtual space (S4.2): every terminal labelled with it
// is killed and removed under the S3.10 rule (it must carry bermuda.run or
// bermuda.owned=1; anything else is left alone), then the entry is deleted.
//
// The entry goes last, and stays when a terminal could not be removed, so the
// close can be repeated: a space whose entry is gone but whose terminals live on
// is one nobody can find to close again. A space with no entry is the "no such
// workspace" class, after its labelled terminals have been swept.
//
// The one exception to that order is the terminal this very process runs in, and
// those it was started from (R36): a parked run's evidence tab is a shell in the
// space, and "bermuda flow close" typed there would otherwise end itself halfway and
// leave the entry behind. They are ended after everything else, the entry included.
//
// Ending them also ends whatever the caller still had to do, the removal of the
// finished terminals included. A caller with anything left to do uses FdCloseSpace,
// which hands them back instead.
func (h *HC) WorkspaceClose(ctx context.Context, workspaceID string) error {
	own, err := h.FdCloseSpace(ctx, workspaceID, nil)
	for _, id := range strings.Fields(own) {
		if err := h.KillOwned(ctx, id); err != nil {
			return fmt.Errorf("close workspace %s: could not remove %s: %w", workspaceID, id, err)
		}
	}
	return err
}

// FdCloseSpace is WorkspaceClose for a caller that may itself be running in the
// space, or may no longer own it.
//
// own names the terminals of the space that this process runs in: its own (R33) and
// those that one was started from (R36), which hc ends it with. Ids separated by a
// space, innermost first, "" for none. They are still up: everything else has been
// done, and the caller ends them once nothing is left to do that must not be cut off.
// It is set only when the close got that far, which includes a space with no entry.
//
// mine, when given, is asked about the space's label before anything is touched
// (R26). A space it turns down is somebody else's by now: it is left exactly as it
// is and the answer is the "no such workspace" class.
func (h *HC) FdCloseSpace(ctx context.Context, workspaceID string, mine func(label string) bool) (own string, err error) {
	if !IsVirtualSpaceID(workspaceID) {
		return "", WorkspaceGoneError(workspaceID)
	}
	var read *Doc
	if mine != nil {
		doc, err := h.DocGet(ctx, SpacesDocName)
		if err != nil {
			return "", fmt.Errorf("close workspace %s: %w", workspaceID, err)
		}
		_, spaces, err := spcDecode(doc.Value)
		if err != nil {
			return "", fmt.Errorf("close workspace %s: %w", workspaceID, err)
		}
		if raw, ok := spaces[workspaceID]; ok && !mine(spcLabelOf(raw)) {
			return "", WorkspaceGoneError(workspaceID)
		}
		read = &doc
	}
	terms, err := h.ListTerminals(ctx, ListOpts{Labels: map[string]string{LabelSpace: workspaceID}, All: true})
	if err != nil {
		return "", fmt.Errorf("close workspace %s: %w", workspaceID, err)
	}
	terms = slices.DeleteFunc(terms, func(t Terminal) bool { return !t.Owned() })
	var lineage []string
	if len(terms) > 0 {
		// Not knowing which of them this process hangs on is no reason to guess.
		if lineage, err = h.FeLineage(ctx); err != nil {
			return "", fmt.Errorf("close workspace %s: %w", workspaceID, err)
		}
	}
	var failed []error
	inside := map[string]bool{}
	for _, t := range terms {
		if slices.Contains(lineage, t.ID()) {
			inside[t.ID()] = true
			continue
		}
		if err := h.KillOwned(ctx, t.Address); err != nil && !errors.Is(err, ErrNotOwned) {
			failed = append(failed, fmt.Errorf("%s: %w", t.ID(), err))
		}
	}
	if len(failed) > 0 {
		return "", fmt.Errorf("close workspace %s: could not remove %w", workspaceID, errors.Join(failed...))
	}
	self := strings.Join(slices.DeleteFunc(lineage, func(id string) bool { return !inside[id] }), " ")
	found := false
	_, err = h.fdDocUpdateFrom(ctx, SpacesDocName, read, func(current json.RawMessage) (any, error) {
		found = false
		top, spaces, err := spcDecode(current)
		if err != nil {
			return nil, err
		}
		if _, ok := spaces[workspaceID]; !ok {
			return nil, ErrDocUnchanged
		}
		found = true
		delete(spaces, workspaceID)
		return spcEncode(top, spaces)
	})
	if err != nil {
		return "", fmt.Errorf("close workspace %s: %w", workspaceID, err)
	}
	if !found {
		return self, WorkspaceGoneError(workspaceID)
	}
	return self, nil
}

// TabCreate creates an owned terminal in a virtual space (S4.1a): a shell in cwd
// with env, labelled bermuda.space=<id> and bermuda.owned=1, titled label. Its
// id is hc:tN, as PaneID and as TabID. A space the document does not hold is the
// "no such workspace" class; a real herdr-app space cannot take a new terminal
// without a window, so it is refused.
func (h *HC) TabCreate(ctx context.Context, workspaceID, label, cwd string, env map[string]string) (*herdrcli.Pane, error) {
	if !IsVirtualSpaceID(workspaceID) {
		return nil, fmt.Errorf("create tab: %q is not a virtual space (hc:vs-<slug>): the hc backend opens terminals only in spaces of its own", workspaceID)
	}
	if _, err := h.spcReadEntry(ctx, workspaceID); err != nil {
		return nil, fmt.Errorf("create tab: %w", err)
	}
	pane, err := h.spcStartTerminal(ctx, workspaceID, label, cwd, env)
	if err != nil {
		return nil, fmt.Errorf("create tab: %w", err)
	}
	return pane, nil
}

// spcPaneList lists the live terminals labelled with a virtual space (S4.1a).
func (h *HC) spcPaneList(ctx context.Context, workspaceID string) ([]herdrcli.Pane, error) {
	terms, err := h.ListTerminals(ctx, ListOpts{Labels: map[string]string{LabelSpace: workspaceID}})
	if err != nil {
		return nil, err
	}
	out := make([]herdrcli.Pane, 0, len(terms))
	for _, t := range terms {
		if !t.Live() {
			continue
		}
		label := t.Labels[LabelTitle]
		if label == "" {
			label = t.Name
		}
		// The folder it was opened in, not where its program is now (fdCWD): parking
		// recognises a space's evidence terminal by it, also after somebody has used
		// that shell and left the directory.
		out = append(out, herdrcli.Pane{
			PaneID: t.ID(), TabID: t.ID(), WorkspaceID: workspaceID,
			AgentStatus: runStatusOf(t), CWD: t.CWD, Label: label,
		})
	}
	return out, nil
}

// SpcTab is a tab of herdr-app's layout and what sits in it.
type SpcTab struct {
	SpaceID   string // hc:<space id>
	SpaceName string
	ID        string // the layout document's id for the tab
	Name      string
	Terminals []string // addresses (t7), every terminal in the tab's tree
}

// SpcTabOf finds the tab that holds a terminal in herdr-app's layout document
// (S4.6). found is false when no tab does, which is not an error.
func (h *HC) SpcTabOf(ctx context.Context, terminal string) (SpcTab, bool, error) {
	addr := TrimHCID(terminal)
	doc, err := h.ReadAppDoc(ctx)
	if err != nil {
		return SpcTab{}, false, err
	}
	space, tab, ok := doc.Locate(addr)
	if !ok {
		return SpcTab{}, false, nil
	}
	return SpcTab{
		SpaceID: HCID(space.ID), SpaceName: space.DisplayName(),
		ID: tab.ID, Name: tab.Name, Terminals: tab.Root.Terminals(),
	}, true, nil
}

// TabRename renames the tab that holds a terminal, in herdr-app (S4.6). tabID is
// the terminal's id (hc:t7), which is what every pane and tab id of this backend
// is. It needs a herdr-app window: with none the error has kind "no_window"
// (IsKind), and a terminal that sits in no tab of the layout is an error too.
func (h *HC) TabRename(ctx context.Context, tabID, label string) error {
	if TrimHCID(tabID) == "" {
		return errors.New("rename tab: no terminal id")
	}
	tab, found, err := h.SpcTabOf(ctx, tabID)
	if err != nil {
		return fmt.Errorf("rename tab: %w", err)
	}
	if !found {
		return fmt.Errorf("rename tab: %s sits in no tab of herdr-app's layout", HCID(tabID))
	}
	if _, err := h.AppDo(ctx, "tab.rename", map[string]any{"id": tab.ID, "name": label}); err != nil {
		return fmt.Errorf("rename tab: %w", err)
	}
	return nil
}

// SpcRunTerminal finds the terminal a run was launched in (S4.5, R5): the one
// run.TabID names (hc:tN), finished or live; failing that, a terminal labelled
// bermuda.agent=<agentName> that is not another run's (a persistent agent keeps
// its name from run to run, and a later run's terminal says nothing about this
// one). found is false only when hc answered and there is no such terminal. A
// failure to ask is an error: it must never be read as "gone".
func (h *HC) SpcRunTerminal(ctx context.Context, tabID, runID, agentName string) (Terminal, bool, error) {
	if addr := TrimHCID(tabID); addr != "" {
		t, err := h.GetTerminal(ctx, addr)
		if err == nil {
			return t, true, nil
		}
		if !IsNotFound(err) {
			return Terminal{}, false, err
		}
	}
	agentName = strings.TrimSpace(agentName)
	if agentName == "" {
		return Terminal{}, false, nil
	}
	terms, err := h.ListTerminals(ctx, ListOpts{Labels: map[string]string{LabelAgent: agentName}, All: true})
	if err != nil {
		return Terminal{}, false, err
	}
	var best *Terminal
	for i := range terms {
		t := terms[i]
		if owner := t.Labels[LabelRun]; owner != "" && runID != "" && owner != runID {
			continue
		}
		if best == nil || spcNewer(t, *best) {
			best = &terms[i]
		}
	}
	if best == nil {
		return Terminal{}, false, nil
	}
	return *best, true, nil
}

// spcNewer: a live terminal beats a finished one, then the higher address wins
// (addresses only grow). They are base 36 after the "t": measured on hc 0.1.23,
// t1x, t1y, t1z are consecutive, so "tz" is older than "t10".
func spcNewer(a, b Terminal) bool {
	if a.Live() != b.Live() {
		return a.Live()
	}
	an, aerr := strconv.ParseInt(strings.TrimPrefix(a.Address, "t"), 36, 64)
	bn, berr := strconv.ParseInt(strings.TrimPrefix(b.Address, "t"), 36, 64)
	if aerr != nil || berr != nil {
		return a.Address > b.Address
	}
	return an > bn
}
