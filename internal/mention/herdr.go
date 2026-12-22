package mention

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// herd is Herd backed by the real herdr CLI.
type herd struct {
	client herdr.Backend
	// timeout bounds each herdr call. Delivery happens on the path of a command
	// that has already done its real work — the message is posted — so it must
	// not be able to hang there because herdr is wedged.
	timeout time.Duration
}

// FromHerdr wraps a herdr backend as the herd a message is delivered into. A nil
// backend means there is no herdr, and gives a nil Herd.
func FromHerdr(c herdr.Backend) Herd {
	if c == nil {
		return nil
	}
	return herd{client: c, timeout: callTimeout}
}

// callTimeout is how long any one herdr call gets. `agent prompt` without
// --wait returns as soon as the text is submitted, so this is generous for the
// normal case and short enough that a stuck herdr costs a post nothing it
// cannot afford.
const callTimeout = 5 * time.Second

// thrDeliverTimeout is how long one delivery gets. The TUI's is callTimeout. On hc
// a terminal that has only just started refuses with "unavailable" until its output
// settles, and S2.7 has the send retry for up to 15 s and spend at most 20 s on one
// target: a 5 s bound here would cut that off and turn the refusal into a timeout.
// The bound is the send's own total plus one call's worth of slack, so it is a
// backstop and the retry rule stays the one that decides.
func thrDeliverTimeout(c herdr.Backend, base time.Duration) time.Duration {
	if c.Name() == herdr.NameHC {
		return herdr.DefaultSendTotal + base
	}
	return base
}

// thrLister is what the hc backend offers beyond the Backend interface: its live
// agents with the registered name kept apart from the terminal's own (S2.6).
type thrLister interface {
	ThrLive(ctx context.Context) ([]herdr.ThrAgent, error)
}

// Live lists the agents that exist, joined to their panes for the labels.
//
// The pane list is a second call and is allowed to fail on its own: a label is
// one of three names an agent answers to, and losing it leaves `@name` and
// `@directory` still working. Losing the agent list is different — then nobody
// can be reached and the caller is told.
func (h herd) Live(ctx context.Context) ([]Agent, error) {
	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()

	if l, ok := h.client.(thrLister); ok {
		return thrLive(ctx, l)
	}
	agents, err := h.client.AgentList(ctx)
	if err != nil {
		return nil, err
	}
	labels := map[string]string{}
	if panes, err := h.client.PaneList(ctx, ""); err == nil {
		for _, p := range panes {
			if p.Label != "" {
				labels[p.PaneID] = p.Label
			}
		}
	}
	out := make([]Agent, 0, len(agents))
	for _, a := range agents {
		if a.PaneID == "" {
			// Nothing to prompt: the target is the pane, so an agent without one
			// cannot be reached however it was named.
			continue
		}
		if herdrcli.IsBoardAgent(a.Agent) {
			// The board reports its own pane as an agent so that bermuda has a
			// row in Herdr's sidebar. It is not something to talk to: a mention
			// delivered here is typed into a TUI as keystrokes, where a single
			// letter is an action and one of them runs the selected job.
			//
			// It would be reached by accident rather than on purpose, too. The
			// board sits in ~/…/bermuda, and an unnamed agent answers to the
			// basename of its directory — so `@bermuda` would find it, and
			// `@all` would find it every time.
			continue
		}
		out = append(out, Agent{
			Target:    a.PaneID,
			Name:      a.Name,
			Label:     labels[a.PaneID],
			Dir:       a.CWD,
			Workspace: a.WorkspaceID,
		})
	}
	return out, nil
}

// thrLive is Live on the hc backend (S2.5, S2.6). Name is the registered name
// only, the label bermuda.name: that is what outranks a directory or a terminal
// name. The terminal's own hc name is the label, one of the looser names an agent
// answers to. The board's terminal is already left out by hc's own list (it
// carries bermuda.board=1), so there is no row to skip here.
func thrLive(ctx context.Context, l thrLister) ([]Agent, error) {
	live, err := l.ThrLive(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Agent, 0, len(live))
	for _, a := range live {
		if a.ID == "" {
			continue
		}
		out = append(out, Agent{
			Target:    a.ID,
			Name:      a.Registered,
			Label:     a.TermName,
			Dir:       a.CWD,
			Workspace: a.Space,
		})
	}
	return out, nil
}

// Deliver pushes the text into one agent's pane.
func (h herd) Deliver(ctx context.Context, target, text string) error {
	ctx, cancel := context.WithTimeout(ctx, thrDeliverTimeout(h.client, h.timeout))
	defer cancel()
	return h.client.AgentNotify(ctx, target, text)
}

// Me is what this process knows about which agent it is.
//
// HERDR_PANE_ID is injected into every pane herdr starts, which covers an
// interactive agent, a bermuda run, and a shell a person opened — so the
// speaker is identified exactly rather than by name matching, and `@all` cannot
// hand an agent its own message back. Under herdr-core the same is
// hc:$HC_TERMINAL_ID (S2.1).
func Me(name string) Self {
	return Self{Target: thrSelf(), Name: name}
}

// thrSelf is this process's own terminal id, whichever herdr it sits in.
//
// Which backend is selected is S1.2's question and it can probe; the speaker's
// id must not, since it is asked of every post. So it reads only the variables
// that settle it. An id of the backend that is not selected matches nothing,
// which makes the choice safe to get wrong: the mention then falls back on
// matching the speaker by name, as it always has.
//
//   - a single id is that id, whichever backend it belongs to;
//   - both set: BERMUDA_HERDR says which, else HERDR_BIN_PATH means the TUI, else
//     herdr-core, the order S1.2 gives steps 1 to 3.
func thrSelf() string {
	pane := os.Getenv("HERDR_PANE_ID")
	terminal := herdr.SelfID(herdr.NameHC)
	switch {
	case terminal == "":
		return pane
	case strings.TrimSpace(pane) == "":
		return terminal
	}
	switch os.Getenv(herdr.EnvBackend) {
	case herdr.NameTUI:
		return pane
	case herdr.NameHC:
		return terminal
	}
	if strings.TrimSpace(os.Getenv("HERDR_BIN_PATH")) != "" {
		return pane
	}
	return terminal
}
