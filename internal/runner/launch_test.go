package runner

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr"
	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// launchBackend is a herdr.Backend that implements only what a run touches
// after a job names its space. Embedding the interface leaves every other
// method nil, so a call the runner should no longer make (TabCreate, or the
// shell-prompt wait and agent start it used to compose) panics the test
// instead of passing quietly.
type launchBackend struct {
	herdr.Backend

	launchSpecs []herdr.LaunchSpec
	launched    *herdr.Launched
	launchErr   error
	closed      []string
	closeErr    error
}

func (b *launchBackend) WorkspaceGet(_ context.Context, id string) (*herdrcli.Workspace, error) {
	return &herdrcli.Workspace{WorkspaceID: id, Label: "flow"}, nil
}

func (b *launchBackend) Launch(_ context.Context, spec herdr.LaunchSpec) (*herdr.Launched, error) {
	b.launchSpecs = append(b.launchSpecs, spec)
	return b.launched, b.launchErr
}

func (b *launchBackend) TabClose(_ context.Context, tabID string) error {
	b.closed = append(b.closed, tabID)
	return b.closeErr
}

func (b *launchBackend) ReportPaneMetadata(context.Context, string, string, herdrcli.PaneMetadata) error {
	return nil
}

func (b *launchBackend) AgentPrompt(context.Context, string, string, time.Duration) (herdrcli.AgentStatus, error) {
	return herdrcli.StatusDone, nil
}

func (b *launchBackend) AgentRead(context.Context, string) (string, error) { return "", nil }

func launchJob() Job {
	return Job{
		ID: "nightly", Prompt: "do it", CWD: "/work", Kind: "claude",
		AgentArgs: []string{"--model", "opus"}, WorkspaceID: "ws-1",
		Env: map[string]string{"EXTRA": "1"},
	}
}

// A run is one Launch: the three calls it used to make are the backend's
// business now, and everything they were given travels in the spec.
func TestExecuteLaunchesThroughOneBackendCall(t *testing.T) {
	b := &launchBackend{launched: &herdr.Launched{PaneID: "p1", TabID: "t1"}}
	r := &Runner{Herdr: b, StateDir: t.TempDir()}
	runDir := filepath.Join(t.TempDir(), "run-r1")

	run, _ := r.ExecuteIn(context.Background(), launchJob(), "r1", runDir)

	if len(b.launchSpecs) != 1 {
		t.Fatalf("Launch called %d times, want 1", len(b.launchSpecs))
	}
	spec := b.launchSpecs[0]
	if spec.WorkspaceID != "ws-1" || spec.TabLabel != "nightly" || spec.CWD != "/work" || spec.Kind != "claude" {
		t.Errorf("spec = %+v", spec)
	}
	if spec.AgentName != run.AgentName || spec.AgentName != agentName("nightly", "r1") {
		t.Errorf("AgentName = %q, run is %q", spec.AgentName, run.AgentName)
	}
	if spec.RunID != "r1" || spec.JobID != "nightly" {
		t.Errorf("RunID/JobID = %q/%q", spec.RunID, spec.JobID)
	}
	if spec.Timeout != 60*time.Second {
		t.Errorf("Timeout = %s, want the 60s default", spec.Timeout)
	}
	for k, want := range map[string]string{"BERMUDA_RUN_DIR": runDir, "BERMUDA_JOB_ID": "nightly", "EXTRA": "1"} {
		if spec.Env[k] != want {
			t.Errorf("Env[%s] = %q, want %q", k, spec.Env[k], want)
		}
	}
	// The run directory is widened for claude before the launch, as it was
	// between the tab and the agent start.
	if got := strings.Join(spec.AgentArgs, " "); got != "--model opus --add-dir "+runDir {
		t.Errorf("AgentArgs = %q", got)
	}
	if run.TabID != "t1" || run.PaneID != "p1" {
		t.Errorf("run recorded tab %q pane %q, want t1 / p1", run.TabID, run.PaneID)
	}
}

func TestExecuteHonoursStartTimeoutInTheSpec(t *testing.T) {
	b := &launchBackend{launched: &herdr.Launched{PaneID: "p1", TabID: "t1"}}
	r := &Runner{Herdr: b, StateDir: t.TempDir(), StartTimeout: 7 * time.Second}
	_, _ = r.ExecuteIn(context.Background(), launchJob(), "r1", t.TempDir())
	if got := b.launchSpecs[0].Timeout; got != 7*time.Second {
		t.Errorf("Timeout = %s, want 7s", got)
	}
}

// An agent that never started leaves a tab nobody will attend to: it is
// closed, and the run no longer claims it.
func TestExecuteClosesTheTabWhenTheAgentNeverStarted(t *testing.T) {
	startErr := errors.New("start agent: " + (&herdrcli.Error{Code: "agent_name_taken", Message: "taken"}).Error())
	b := &launchBackend{launched: &herdr.Launched{PaneID: "p1", TabID: "t1"}, launchErr: startErr}
	r := &Runner{Herdr: b, StateDir: t.TempDir()}

	run, err := r.ExecuteIn(context.Background(), launchJob(), "r1", t.TempDir())

	if err == nil || err.Error() != startErr.Error() {
		t.Fatalf("err = %v, want exactly the backend's start error %q", err, startErr)
	}
	if len(b.closed) != 1 || b.closed[0] != "t1" {
		t.Errorf("closed = %v, want [t1]", b.closed)
	}
	if run.TabID != "" || run.PaneID != "p1" {
		t.Errorf("run tab %q pane %q, want the tab cleared once closed and the pane kept", run.TabID, run.PaneID)
	}
}

func TestExecuteKeepsTheTabIdWhenItCouldNotBeClosed(t *testing.T) {
	b := &launchBackend{
		launched:  &herdr.Launched{PaneID: "p1", TabID: "t1"},
		launchErr: errors.New("start agent: boom"), closeErr: errors.New("close refused"),
	}
	r := &Runner{Herdr: b, StateDir: t.TempDir()}
	run, _ := r.ExecuteIn(context.Background(), launchJob(), "r1", t.TempDir())
	if run.TabID != "t1" {
		t.Errorf("run.TabID = %q, want t1 kept so a human can find the tab that would not close", run.TabID)
	}
}

// No Launched, no tab: nothing to close, and the error says "create tab" as it
// did when the runner made that call itself.
func TestExecuteClosesNothingWhenNoTabWasCreated(t *testing.T) {
	b := &launchBackend{launchErr: errors.New("create tab: herdr: workspace_not_found: gone")}
	r := &Runner{Herdr: b, StateDir: t.TempDir()}

	run, err := r.ExecuteIn(context.Background(), launchJob(), "r1", t.TempDir())

	if err == nil || !strings.HasPrefix(err.Error(), "create tab: ") {
		t.Fatalf("err = %v", err)
	}
	if len(b.closed) != 0 {
		t.Errorf("closed %v, want nothing: no tab was created", b.closed)
	}
	if run.TabID != "" || run.PaneID != "" {
		t.Errorf("run recorded tab %q pane %q for a launch that made none", run.TabID, run.PaneID)
	}
}
