package herdr

import (
	"context"
	"fmt"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// Down is the Backend for a machine where selection failed: every call returns
// the selection error. Callers already treat a herdr that does not answer as
// degradation, so handing them one that never does is the same as handing them
// a herdr CLI that is not installed.
func Down(err error) Backend { return down{err: err} }

type down struct{ err error }

func (d down) Name() string { return "none" }

// Launch words its error as the TUI client's does when it cannot open a tab,
// because the runner writes the text into the run record.
func (d down) Launch(context.Context, LaunchSpec) (*Launched, error) {
	return nil, fmt.Errorf("create tab: %w", d.err)
}

func (d down) AgentList(context.Context) ([]herdrcli.Agent, error) { return nil, d.err }
func (d down) AgentGet(context.Context, string) (*herdrcli.Agent, error) {
	return nil, d.err
}
func (d down) AgentNotify(context.Context, string, string) error { return d.err }
func (d down) AgentPrompt(context.Context, string, string, time.Duration) (herdrcli.AgentStatus, error) {
	return herdrcli.StatusUnknown, d.err
}
func (d down) AgentWait(context.Context, string, time.Duration, ...herdrcli.AgentStatus) error {
	return d.err
}
func (d down) AgentRead(context.Context, string) (string, error) { return "", d.err }
func (d down) AgentRename(context.Context, string, string) error { return d.err }
func (d down) AgentClearName(context.Context, string) error      { return d.err }
func (d down) ReportPaneMetadata(context.Context, string, string, herdrcli.PaneMetadata) error {
	return d.err
}
func (d down) PaneList(context.Context, string) ([]herdrcli.Pane, error) { return nil, d.err }
func (d down) TabCreate(context.Context, string, string, string, map[string]string) (*herdrcli.Pane, error) {
	return nil, d.err
}
func (d down) TabClose(context.Context, string) error          { return d.err }
func (d down) TabRename(context.Context, string, string) error { return d.err }
func (d down) WorkspaceCreate(context.Context, string, string, map[string]string) (*herdrcli.Workspace, *herdrcli.Pane, error) {
	return nil, nil, d.err
}
func (d down) WorkspaceGet(context.Context, string) (*herdrcli.Workspace, error) {
	return nil, d.err
}
func (d down) WorkspaceList(context.Context) ([]herdrcli.Workspace, error) { return nil, d.err }
func (d down) WorkspaceRename(context.Context, string, string) error       { return d.err }
func (d down) WorkspaceClose(context.Context, string) error                { return d.err }
