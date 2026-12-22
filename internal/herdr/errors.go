package herdr

import (
	"errors"
	"fmt"

	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// The error classes the runner and reconcile branch on, as constructors, so
// the hc backend and the TUI backend return the same thing for the same
// situation. The classes stay *herdrcli.Error: callers test them with
// herdrcli.Code and have never had a reason to learn another type.
const (
	// CodeTimeout: a wait ran out of time. The agent was watched for the whole
	// budget and never settled, so the run is parked as timed out.
	CodeTimeout = "timeout"
	// CodePromptStalled: nothing could be typed into the agent. The runner
	// resubmits on it.
	CodePromptStalled = "agent_prompt_stalled"
	// CodePaneBusy: the terminal was not ready to start an agent. The launch
	// retries on it.
	CodePaneBusy = "agent_pane_busy"
	// CodeAgentGone and CodeWorkspaceGone are what herdr itself answers for an
	// agent or workspace that does not exist. Reconcile treats any error as gone,
	// but these are the codes a TUI user would see, so hc says the same words.
	CodeAgentGone     = "agent_not_found"
	CodeWorkspaceGone = "workspace_not_found"
	// FdCodeNameTaken is what herdr answers a rename to a name another live agent
	// holds.
	FdCodeNameTaken = "agent_name_taken"
)

// TimeoutError is a wait that ran out of time.
func TimeoutError(format string, args ...any) *herdrcli.Error {
	return &herdrcli.Error{Code: CodeTimeout, Message: fmt.Sprintf(format, args...)}
}

// PromptStalledError is a prompt that could not be typed.
func PromptStalledError(format string, args ...any) *herdrcli.Error {
	return &herdrcli.Error{Code: CodePromptStalled, Message: fmt.Sprintf(format, args...)}
}

// PaneBusyError is a terminal not yet ready for an agent.
func PaneBusyError(format string, args ...any) *herdrcli.Error {
	return &herdrcli.Error{Code: CodePaneBusy, Message: fmt.Sprintf(format, args...)}
}

// GoneError is an agent or terminal that does not exist at all.
func GoneError(target string) *herdrcli.Error {
	return &herdrcli.Error{Code: CodeAgentGone, Message: fmt.Sprintf("agent target %s not found", target)}
}

// WorkspaceGoneError is a workspace that does not exist.
func WorkspaceGoneError(id string) *herdrcli.Error {
	return &herdrcli.Error{Code: CodeWorkspaceGone, Message: fmt.Sprintf("workspace %s not found", id)}
}

// FdNameTakenError is a name another live agent is registered under.
func FdNameTakenError(name, holder string) *herdrcli.Error {
	return &herdrcli.Error{Code: FdCodeNameTaken, Message: fmt.Sprintf("the name %s is held by %s, a live agent", name, holder)}
}

// ErrNotImplemented is what a method the hc backend has no implementation for
// yet returns. A sentinel so a caller that merges several sources can tell "this
// source is not built" from "this source failed".
var ErrNotImplemented = errors.New("not implemented in hc backend yet")

func notImplemented(method string) error {
	return fmt.Errorf("%s: %w", method, ErrNotImplemented)
}
