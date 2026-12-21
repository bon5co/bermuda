package herdr

import (
	"context"
	"errors"

	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// The Backend methods that two slices both have a half of are defined here and
// hand each half to its owner, so neither slice edits the other's file:
//
//	PaneList, WorkspaceGet   a virtual-space id goes to hc_spaces.go (spc*),
//	                         every other id to hc_threads.go (thr*)
//	WorkspaceList            the real spaces from hc_threads.go plus the
//	                         virtual ones from hc_spaces.go
//
// Every other Backend method lives in exactly one slice file, chosen by the
// story that specifies it: hc_threads.go (S2.*), hc_run.go (S3.*),
// hc_spaces.go (S4.*).

// PaneList lists panes, optionally those of one workspace.
func (h *HC) PaneList(ctx context.Context, workspaceID string) ([]herdrcli.Pane, error) {
	if IsVirtualSpaceID(workspaceID) {
		return h.spcPaneList(ctx, workspaceID)
	}
	return h.thrPaneList(ctx, workspaceID)
}

// WorkspaceGet looks one workspace up by id.
func (h *HC) WorkspaceGet(ctx context.Context, workspaceID string) (*herdrcli.Workspace, error) {
	if IsVirtualSpaceID(workspaceID) {
		return h.spcWorkspaceGet(ctx, workspaceID)
	}
	return h.thrWorkspaceGet(ctx, workspaceID)
}

// WorkspaceList lists every workspace: those in herdr-app's layout, then
// bermuda's virtual ones. A virtual side that is not built yet counts as having
// none, so the real spaces are still listed while the slices land one by one;
// any other failure of either side is the whole call's failure, because a list
// missing half its spaces is how the daemon would close threads that are alive.
func (h *HC) WorkspaceList(ctx context.Context) ([]herdrcli.Workspace, error) {
	return mergeWorkspaces(ctx, h.thrWorkspaceList, h.spcWorkspaceList)
}

// mergeWorkspaces is WorkspaceList over its two halves, separate so the rule
// for a half that is not built yet can be tested without building it.
func mergeWorkspaces(ctx context.Context, real, virtual func(context.Context) ([]herdrcli.Workspace, error)) ([]herdrcli.Workspace, error) {
	spaces, err := real(ctx)
	if err != nil {
		return nil, err
	}
	virtualSpaces, err := virtual(ctx)
	if err != nil {
		if errors.Is(err, ErrNotImplemented) {
			return spaces, nil
		}
		return nil, err
	}
	return append(spaces, virtualSpaces...), nil
}
