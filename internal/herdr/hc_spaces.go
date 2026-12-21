package herdr

// Owner: s3 (flow spaces, reconcile, tab title on hc, S4.*). Everything here is
// a stub until that slice lands; do not put shared helpers in this file.

import (
	"context"

	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// WorkspaceCreate creates a virtual space (S4.1, S4.2).
func (h *HC) WorkspaceCreate(ctx context.Context, label, cwd string, env map[string]string) (*herdrcli.Workspace, *herdrcli.Pane, error) {
	return nil, nil, notImplemented("WorkspaceCreate")
}

// WorkspaceRename relabels a virtual space (S4.2, S4.4).
func (h *HC) WorkspaceRename(ctx context.Context, workspaceID, label string) error {
	return notImplemented("WorkspaceRename")
}

// WorkspaceClose closes a virtual space and its terminals (S4.2).
func (h *HC) WorkspaceClose(ctx context.Context, workspaceID string) error {
	return notImplemented("WorkspaceClose")
}

// TabCreate creates an owned terminal in a virtual space (S4.1a).
func (h *HC) TabCreate(ctx context.Context, workspaceID, label, cwd string, env map[string]string) (*herdrcli.Pane, error) {
	return nil, notImplemented("TabCreate")
}

// TabRename renames the tab holding a terminal in herdr-app (S4.6).
func (h *HC) TabRename(ctx context.Context, tabID, label string) error {
	return notImplemented("TabRename")
}

// spcPaneList lists the terminals labelled with a virtual space (S4.1a).
func (h *HC) spcPaneList(ctx context.Context, workspaceID string) ([]herdrcli.Pane, error) {
	return nil, notImplemented("PaneList (virtual space)")
}

// spcWorkspaceGet looks up a virtual space (S4.2).
func (h *HC) spcWorkspaceGet(ctx context.Context, workspaceID string) (*herdrcli.Workspace, error) {
	return nil, notImplemented("WorkspaceGet (virtual space)")
}

// spcWorkspaceList lists every virtual space (S2.10, S4.1).
func (h *HC) spcWorkspaceList(ctx context.Context) ([]herdrcli.Workspace, error) {
	return nil, notImplemented("WorkspaceList (virtual spaces)")
}
