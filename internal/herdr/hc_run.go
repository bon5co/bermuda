package herdr

// Owner: s2 (runner on hc, S3.*). Everything here is a stub until that slice
// lands; do not put shared helpers in this file.

import (
	"context"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// Launch starts a run's agent headless with hc run (S3.1).
func (h *HC) Launch(ctx context.Context, spec LaunchSpec) (*Launched, error) {
	return nil, notImplemented("Launch")
}

// AgentGet reports an agent's state (S3.6).
func (h *HC) AgentGet(ctx context.Context, target string) (*herdrcli.Agent, error) {
	return nil, notImplemented("AgentGet")
}

// AgentPrompt submits a prompt and waits for the turn to settle (S3.5).
func (h *HC) AgentPrompt(ctx context.Context, target, text string, timeout time.Duration) (herdrcli.AgentStatus, error) {
	return herdrcli.StatusUnknown, notImplemented("AgentPrompt")
}

// AgentWait waits for an agent to reach a status (S3.7).
func (h *HC) AgentWait(ctx context.Context, target string, timeout time.Duration, until ...herdrcli.AgentStatus) error {
	return notImplemented("AgentWait")
}

// AgentRead returns an agent's terminal text (S3.8).
func (h *HC) AgentRead(ctx context.Context, target string) (string, error) {
	return "", notImplemented("AgentRead")
}

// ReportPaneMetadata labels a run's terminal (S3.9).
func (h *HC) ReportPaneMetadata(ctx context.Context, paneID, source string, opts herdrcli.PaneMetadata) error {
	return notImplemented("ReportPaneMetadata")
}

// TabClose kills and removes a run's terminal (S3.10).
func (h *HC) TabClose(ctx context.Context, tabID string) error {
	return notImplemented("TabClose")
}
