package herdrcli

import (
	"context"
	"fmt"
	"time"
)

// BackendName is what Name reports for this client: the herdr TUI server.
const BackendName = "tui"

// Name reports which herdr backend this client talks to. It is how callers
// holding the herdr.Backend interface tell the TUI client from the hc one
// without a type switch.
func (c *Client) Name() string { return BackendName }

// LaunchSpec is everything one agent launch needs, whichever backend runs it.
//
// It lives here rather than in internal/herdr because *Client has to satisfy
// herdr.Backend, Launch included, and herdr imports this package: a type
// declared the other way round would be an import cycle. herdr re-exports both
// names as aliases, so callers write herdr.LaunchSpec.
type LaunchSpec struct {
	// WorkspaceID is the space the agent's tab opens in.
	WorkspaceID string
	// TabLabel names the tab. The runner passes the job id.
	TabLabel string
	// CWD is the agent's working directory.
	CWD string
	// Env is injected into the launched shell, which is how BERMUDA_RUN_DIR
	// reaches the agent.
	Env map[string]string
	// AgentName is the name the agent is registered under (1-32 chars of
	// [a-z0-9-_]).
	AgentName string
	// Kind is the herdr agent kind, e.g. "claude".
	Kind string
	// AgentArgs go to the agent binary after "--".
	AgentArgs []string
	// RunID and JobID tag the launched agent. The TUI backend has no use for
	// them; the hc backend turns them into labels.
	RunID string
	JobID string
	// V4StateDir is the state directory the run is recorded in, "" for the default
	// one. The hc backend shows the run under that store's board.
	V4StateDir string
	// Timeout bounds the whole launch: waiting for the shell, then for the
	// agent to start. Zero means the caller's context alone.
	Timeout time.Duration
}

// Launched is where a launched agent ended up.
type Launched struct {
	// PaneID is the id every Agent* call accepts for this agent.
	PaneID string
	// TabID is what TabClose takes, and what a run records as its tab.
	TabID string
}

// agentStartRetry is how long Launch waits before asking herdr to start the
// agent again after it answered agent_pane_busy.
const agentStartRetry = 300 * time.Millisecond

// Launch opens a tab in a workspace and starts an agent in it.
//
// It is TabCreate, WaitShellPrompt and AgentStart composed with the arguments
// and retries the runner used when it made the three calls itself: a pane can
// look idle to process-info and still be refused as agent_pane_busy for a
// moment afterwards, so the start is retried until Timeout runs out.
//
// The error is already worded for the run record: "create tab: ..." when no tab
// exists, "start agent: ..." when one does. In the second case the returned
// *Launched names the tab so the caller can close it; a Launched is returned
// if and only if a tab was created.
func (c *Client) Launch(ctx context.Context, spec LaunchSpec) (*Launched, error) {
	pane, err := c.TabCreate(ctx, spec.WorkspaceID, spec.TabLabel, spec.CWD, spec.Env)
	if err != nil {
		return nil, fmt.Errorf("create tab: %w", err)
	}
	launched := &Launched{PaneID: pane.PaneID, TabID: pane.TabID}
	if err := c.startAgent(ctx, spec, pane.PaneID); err != nil {
		return launched, fmt.Errorf("start agent: %w", err)
	}
	return launched, nil
}

// startAgent waits for the pane's shell prompt and starts the agent, retrying
// while herdr still considers the pane busy.
//
// Shell readiness and agent-start readiness are decided by different parts of
// herdr, so a pane can look idle to process-info and still be rejected as
// agent_pane_busy for a moment afterwards.
func (c *Client) startAgent(ctx context.Context, spec LaunchSpec, paneID string) error {
	timeout := spec.Timeout
	deadline := time.Now().Add(timeout)
	if err := c.WaitShellPrompt(ctx, paneID, timeout); err != nil {
		return err
	}
	var lastErr error
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return fmt.Errorf("agent did not start within %s: %w", timeout, lastErr)
		}
		_, err := c.AgentStart(ctx, spec.AgentName, spec.Kind, paneID, remaining, spec.AgentArgs...)
		if err == nil {
			return nil
		}
		if !Code(err, "agent_pane_busy") {
			return err
		}
		lastErr = err
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(agentStartRetry):
		}
	}
}
