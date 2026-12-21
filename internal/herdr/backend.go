// Package herdr is how bermuda talks to Herdr, whichever Herdr that is.
//
// Two programs can sit behind the name. The Herdr TUI server is the one
// bermuda grew up on: panes, tabs and workspaces addressed by ids it hands out,
// driven through the herdr CLI. Herdr-core is the headless engine behind
// herdr-app: terminals addressed as t7, driven through hc, with no window
// needed. A Backend is the part of either one that bermuda's non-board code
// uses, and Select picks which one this process is talking to.
//
// The interface is the old *herdrcli.Client method set plus Launch. The TUI
// backend is that client itself — see the note on Backend — so everything that
// held a *herdrcli.Client keeps working when handed one.
package herdr

import (
	"context"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// Backend names, as Name reports them and BERMUDA_HERDR spells them.
const (
	NameTUI = herdrcli.BackendName // "tui"
	NameHC  = "hc"
)

// Types shared by both backends. They are declared in herdrcli, which both
// backends already depend on, and re-exported so a caller of this package
// needs one import.
type (
	LaunchSpec   = herdrcli.LaunchSpec
	Launched     = herdrcli.Launched
	Pane         = herdrcli.Pane
	Workspace    = herdrcli.Workspace
	Agent        = herdrcli.Agent
	AgentStatus  = herdrcli.AgentStatus
	PaneMetadata = herdrcli.PaneMetadata
	Error        = herdrcli.Error
)

// Backend is every Herdr operation the non-board code uses.
//
// Callers hold this interface, never a concrete client. The board TUI keeps the
// concrete *herdrcli.Client: it pins and decorates panes in a Herdr TUI
// window, which has no hc counterpart.
//
// The TUI backend is *herdrcli.Client. It is not wrapped by an adapter type
// because the runner's and the mention package's existing tests build a bare
// client and assign it to the field these callers now declare as a Backend, so
// the client has to satisfy the interface as it stands; that is also why
// Launch, LaunchSpec and Launched are declared in herdrcli (herdr imports it,
// not the other way round).
//
// Errors the runner branches on are *herdrcli.Error with Code "timeout",
// "agent_prompt_stalled" or "agent_pane_busy", from either backend. A target
// that does not exist answers with any error; reconcile reads that as gone.
type Backend interface {
	// Name is "tui" or "hc".
	Name() string

	// Launch opens a tab in a workspace and starts an agent in it, as one step.
	// A *Launched comes back if and only if a tab (or terminal) was created,
	// even when the start then failed, so the caller can close it. The error is
	// already worded for the run record: "create tab: ..." or "start agent: ...".
	Launch(ctx context.Context, spec LaunchSpec) (*Launched, error)

	AgentList(ctx context.Context) ([]herdrcli.Agent, error)
	AgentGet(ctx context.Context, target string) (*herdrcli.Agent, error)
	AgentNotify(ctx context.Context, target, text string) error
	AgentPrompt(ctx context.Context, target, text string, timeout time.Duration) (herdrcli.AgentStatus, error)
	AgentWait(ctx context.Context, target string, timeout time.Duration, until ...herdrcli.AgentStatus) error
	AgentRead(ctx context.Context, target string) (string, error)
	AgentRename(ctx context.Context, target, name string) error
	AgentClearName(ctx context.Context, target string) error
	ReportPaneMetadata(ctx context.Context, paneID, source string, opts herdrcli.PaneMetadata) error

	PaneList(ctx context.Context, workspaceID string) ([]herdrcli.Pane, error)
	TabCreate(ctx context.Context, workspaceID, label, cwd string, env map[string]string) (*herdrcli.Pane, error)
	TabClose(ctx context.Context, tabID string) error
	TabRename(ctx context.Context, tabID, label string) error

	WorkspaceCreate(ctx context.Context, label, cwd string, env map[string]string) (*herdrcli.Workspace, *herdrcli.Pane, error)
	WorkspaceGet(ctx context.Context, workspaceID string) (*herdrcli.Workspace, error)
	WorkspaceList(ctx context.Context) ([]herdrcli.Workspace, error)
	WorkspaceRename(ctx context.Context, workspaceID, label string) error
	WorkspaceClose(ctx context.Context, workspaceID string) error
}

var (
	_ Backend = (*herdrcli.Client)(nil)
	_ Backend = (*HC)(nil)
	_ Backend = down{}
)
