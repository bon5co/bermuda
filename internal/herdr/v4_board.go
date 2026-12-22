package herdr

// The board opened on behalf of a shell that cannot draw it: found when it is
// already open, started in a terminal of its own when it is not, and placed in
// the caller's space when a Herdr window is there to show it.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// V4BoardName is the hc name of a board started by V4StartBoard. hc keeps names
// unique among live terminals, which is what makes two agents opening the board
// at the same moment end up with one board.
const V4BoardName = "bermuda-board"

// v4BoardNames is how many names are tried when shells that earlier boards left
// behind hold them: bermuda-board, bermuda-board-2, ...
const v4BoardNames = 5

// v4LabelHerdrSpace is herdr-app's own label: a terminal carrying it is shown in
// that space, in a tab made for it (herdr-app's AGENTS.md, "The model").
const v4LabelHerdrSpace = "herdr.space"

// How long a board that has just been started is given, and how often it is
// looked at. Package variables so a test can shrink them.
var (
	// v4BoardStartFor covers opening the store and reviving the scheduler, which
	// the board does before it draws.
	v4BoardStartFor = 10 * time.Second
	// v4BoardPlaceFor is how long the window gets to put it in a tab.
	v4BoardPlaceFor = 3 * time.Second
	// v4BoardLeftFor is how long a terminal may carry the board's labels with no
	// board reporting there before it counts as left behind. A board sets the two
	// one straight after the other.
	v4BoardLeftFor = time.Second
	v4BoardPoll    = 150 * time.Millisecond
)

// v4BoardEnv is what a board started elsewhere is told of the caller's
// environment. hc starts programs with the login session's environment, so
// without this a caller pointed at another store would be shown the default one.
//
// Named one by one: the variables that say who the caller is (its run, thread,
// agent name, pid) belong to the caller, and a board that inherited them would
// speak as that agent.
var v4BoardEnv = []string{
	"BERMUDA_STATE_DIR", "BERMUDA_MEMORY_DIR", "BERMUDA_INDEX_ROOT", "BERMUDA_INDEX_PYTHON",
	"BERMUDA_CHROMA", "BERMUDA_EDITOR", "BERMUDA_THREAD_HUMAN", "BERMUDA_ROOM_HUMAN",
	"BERMUDA_ALLOW_SCRATCH_DAEMON", EnvBackend, EnvHCBin, EnvHerdrAppBin, "HERDR_APP_HOME",
}

// V4Board is a board and where it is.
type V4Board struct {
	// Address is its terminal, "t7".
	Address string
	// Already is true when it was open before this call.
	Already bool
	// Ready is true once the board has reported itself (R12). A board that is
	// alive but has not within v4BoardStartFor is returned with Ready false.
	Ready bool
	// Space is the display name of the space it was given a tab in, "" when it has
	// none.
	Space string
}

// V4BoardOpen is the address of the open board's terminal, "" when none is open.
// Open means what it means to a run looking for its anchor (R29): labelled, live,
// and the board is what reports a status there. With several, the lowest address
// wins, so the choice is the same on every call.
func (h *HC) V4BoardOpen(ctx context.Context) (string, error) {
	terms, err := h.ListTerminals(ctx, ListOpts{Labels: map[string]string{LabelAnchor: "1"}})
	if err != nil {
		return "", err
	}
	var live []string
	for _, t := range terms {
		if fcAnchors(t) {
			live = append(live, t.Address)
		}
	}
	if len(live) == 0 {
		return "", nil
	}
	sort.Slice(live, func(i, j int) bool {
		if len(live[i]) != len(live[j]) {
			return len(live[i]) < len(live[j])
		}
		return live[i] < live[j]
	})
	return live[0], nil
}

// V4WindowOpen reports whether a herdr-app window answers. "herdr-app status"
// changes nothing in the window, and exits 2 when there is none.
func (h *HC) V4WindowOpen(ctx context.Context) bool {
	_, err := run(ctx, h.AppBin, "", h.callTimeout(), "status")
	return err == nil
}

// V4WindowSpace finds the space of herdr-app's layout a terminal belongs to: the
// one it is labelled with, the one a tab of which holds it, or the same of the
// terminal it was started from. A virtual space is in no window, so it is passed
// over and the search goes on upwards. found is false when there is none.
func (h *HC) V4WindowSpace(ctx context.Context, terminal string) (DocSpace, bool, error) {
	addr := TrimHCID(terminal)
	if addr == "" {
		return DocSpace{}, false, nil
	}
	doc, err := h.ReadAppDoc(ctx)
	if err != nil {
		return DocSpace{}, false, err
	}
	for hop := 0; hop <= maxParentHops && addr != ""; hop++ {
		t, err := h.GetTerminal(ctx, addr)
		if IsNotFound(err) {
			return DocSpace{}, false, nil
		}
		if err != nil {
			return DocSpace{}, false, err
		}
		if id := TrimHCID(t.Labels[LabelSpace]); id != "" {
			for _, s := range doc.Spaces {
				if s.ID == id {
					return s, true, nil
				}
			}
		}
		if s, _, ok := doc.Locate(t.Address); ok {
			return s, true, nil
		}
		addr = TrimHCID(t.Parent)
	}
	return DocSpace{}, false, nil
}

// V4StartBoard starts "<exe> board" in an hc terminal of its own and waits until
// it is up. The terminal is a child of the caller's, when the caller is in one,
// and outlives it.
//
// It is given a tab in the caller's space when a window answers. Failing to find
// the space or to be placed costs the tab, never the board.
func (h *HC) V4StartBoard(ctx context.Context, exe, cwd string) (V4Board, error) {
	var space DocSpace
	placed := false
	if self := getenv("HC_TERMINAL_ID"); self != "" && h.V4WindowOpen(ctx) {
		if s, ok, err := h.V4WindowSpace(ctx, self); err == nil && ok {
			space, placed = s, true
		}
	}
	var out []byte
	for n := 1; ; n++ {
		name := V4BoardName
		if n > 1 {
			name = fmt.Sprintf("%s-%d", V4BoardName, n)
		}
		var err error
		if out, err = h.hc(ctx, v4BoardArgs(name, exe, cwd, space.ID)...); err == nil {
			break
		}
		if !IsKind(err, "name_taken") {
			return V4Board{}, fmt.Errorf("open the board: %w", err)
		}
		b, left, nerr := h.v4BoardNamed(ctx, name)
		if nerr != nil || !left {
			return b, nerr
		}
		if n == v4BoardNames {
			return V4Board{}, fmt.Errorf("open the board: %w; no board runs in %s, end it with `hc kill %s`", err, b.Address, b.Address)
		}
	}
	var started struct {
		Address string `json:"address"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(out), &started); err != nil || started.Address == "" {
		return V4Board{}, fmt.Errorf("open the board: hc run answered without a terminal address (%s)", runDescribeOutput(out))
	}
	b := V4Board{Address: started.Address}
	ready, err := h.v4AwaitBoard(ctx, b.Address)
	if err != nil {
		return V4Board{}, err
	}
	b.Ready = ready
	if placed && h.v4AwaitPlaced(ctx, b.Address, space.ID) {
		b.Space = space.DisplayName()
	}
	return b, nil
}

// v4BoardArgs is the hc command that starts the board.
func v4BoardArgs(name, exe, cwd, space string) []string {
	args := []string{"run", "--bg", "--outlive-parent", "--no-notify", "--name", name}
	if cwd != "" {
		args = append(args, "--cwd", cwd)
	}
	args = append(args, "--label", LabelOwned+"=1")
	if space != "" {
		// The documented form for a terminal that shows up in a space; herdr-app
		// makes the tab.
		args = append(args, "--keep", "--label", v4LabelHerdrSpace+"="+space)
	}
	args = append(args, "--")
	var env []string
	for _, k := range v4BoardEnv {
		if v := os.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	if len(env) > 0 {
		args = append(append(args, "env"), env...)
	}
	return append(args, exe, "board")
}

// v4BoardNamed looks at the terminal that already holds a board's name. It is a
// board somebody else is opening at this moment, and then that board is the
// answer; or it is what an earlier board left behind, and then left is true. The
// core brings a lost terminal back as a shell with its name and labels, and a
// person may be using it, so it is neither ended nor renamed.
func (h *HC) v4BoardNamed(ctx context.Context, name string) (b V4Board, left bool, err error) {
	t, err := h.GetTerminal(ctx, name)
	if err != nil {
		return V4Board{}, false, fmt.Errorf("open the board: %w", err)
	}
	b = V4Board{Address: t.Address, Already: true}
	if t.Labels[LabelAnchor] == "1" && !fcAnchors(t) {
		select {
		case <-ctx.Done():
			return V4Board{}, false, ctx.Err()
		case <-time.After(v4BoardLeftFor):
		}
		if t, err = h.GetTerminal(ctx, t.Address); err == nil && !fcAnchors(t) {
			return b, true, nil
		}
	}
	b.Ready, err = h.v4AwaitBoard(ctx, b.Address)
	if err != nil {
		return V4Board{}, false, err
	}
	return b, !b.Ready, nil
}

// v4AwaitBoard waits until the board in a terminal has reported itself. false
// with no error means it is alive and has not. A board that ended is an error
// carrying the last of what it printed.
func (h *HC) v4AwaitBoard(ctx context.Context, addr string) (bool, error) {
	deadline := time.Now().Add(v4BoardStartFor)
	for {
		t, err := h.GetTerminal(ctx, addr)
		switch {
		case IsNotFound(err):
			return false, fmt.Errorf("the board in %s ended as it started", addr)
		case err == nil && !t.Live():
			return false, h.v4BoardEnded(ctx, addr)
		case err == nil && t.Labels[LabelAnchor] == "1" && fcAnchors(t):
			return true, nil
		}
		// A look that failed says nothing about the board; the deadline is the bound.
		if time.Now().Add(v4BoardPoll).After(deadline) {
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(v4BoardPoll):
		}
	}
}

// v4BoardEnded says why a board that ended did, and removes its terminal, which
// has nothing left to show.
func (h *HC) v4BoardEnded(ctx context.Context, addr string) error {
	text, _ := h.AgentRead(ctx, HCID(addr))
	_ = h.KillOwned(ctx, addr)
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return errors.New("the board ended as it started and printed nothing")
	}
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	return fmt.Errorf("the board ended as it started: %s", strings.Join(lines, " / "))
}

// v4AwaitPlaced waits until herdr-app's layout holds the terminal in the space.
func (h *HC) v4AwaitPlaced(ctx context.Context, addr, space string) bool {
	deadline := time.Now().Add(v4BoardPlaceFor)
	for {
		if doc, err := h.ReadAppDoc(ctx); err == nil {
			if s, _, ok := doc.Locate(addr); ok && s.ID == space {
				return true
			}
		}
		if time.Now().Add(v4BoardPoll).After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(v4BoardPoll):
		}
	}
}
