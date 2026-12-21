package herdr

// Owner: s1 (threads on hc, S2.*). Everything here is a stub until that slice
// lands; do not put shared helpers in this file.

import (
	"context"

	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// AgentList lists live agents (S2.5).
func (h *HC) AgentList(ctx context.Context) ([]herdrcli.Agent, error) {
	return nil, notImplemented("AgentList")
}

// AgentNotify types a thread message into an agent (S2.7).
func (h *HC) AgentNotify(ctx context.Context, target, text string) error {
	return notImplemented("AgentNotify")
}

// AgentRename registers the speaker's name (S2.4).
func (h *HC) AgentRename(ctx context.Context, target, name string) error {
	return notImplemented("AgentRename")
}

// AgentClearName removes the speaker's name (S2.4).
func (h *HC) AgentClearName(ctx context.Context, target string) error {
	return notImplemented("AgentClearName")
}

// thrPaneList lists terminals as panes, for every id but a virtual space's.
func (h *HC) thrPaneList(ctx context.Context, workspaceID string) ([]herdrcli.Pane, error) {
	return nil, notImplemented("PaneList")
}

// thrWorkspaceGet looks up a real (herdr-app) space.
func (h *HC) thrWorkspaceGet(ctx context.Context, workspaceID string) (*herdrcli.Workspace, error) {
	return nil, notImplemented("WorkspaceGet")
}

// thrWorkspaceList lists the spaces in herdr-app's layout (S2.3, S2.10).
func (h *HC) thrWorkspaceList(ctx context.Context) ([]herdrcli.Workspace, error) {
	return nil, notImplemented("WorkspaceList")
}
