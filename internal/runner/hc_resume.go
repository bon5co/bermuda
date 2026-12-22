package runner

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/bon5co/bermuda/v4/internal/flow"
	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// What a flow step's earlier attempt left behind under hc (R35).
//
// A step that parked keeps its terminal open for a person, and a resume launches the
// step under the same run id, so under the same agent name. hc gives a name to one live
// terminal only: until the old one has gone the step cannot start again. The name being
// taken is not what this goes by, though. Only a terminal that carries this very run's
// label is the step's own to end; whoever else holds the name keeps it, and the launch
// fails on it as it always has (S3.2).

// FeHeld is a resume that has to wait: the terminal of the step's earlier attempt is
// still in use. Nothing was ended.
type FeHeld struct {
	ID    string // the terminal, "hc:t7"
	Agent string
	// Inside: the resume was typed in that terminal, or in one started from it, so
	// ending it would end the resume. Otherwise its agent is working.
	Inside bool
}

func (e *FeHeld) Error() string {
	if e.Inside {
		return fmt.Sprintf("this is running inside %s, the terminal of the step's earlier attempt (%s), which a resume ends: resume from another terminal", e.ID, e.Agent)
	}
	return fmt.Sprintf("the agent of the step's earlier attempt is still working in %s (%s): let it finish, or end it with \"hc kill %s\", and resume again", e.ID, e.Agent, herdr.TrimHCID(e.ID))
}

// feFinder is a backend that can find a run's own terminal by its labels (herdr.HC).
// The TUI backend is not asked: what a resume meets there is unchanged (S1.6).
type feFinder interface {
	FeEarlier(ctx context.Context, runID, agent string) (*herdr.Terminal, error)
	FeLineage(ctx context.Context) ([]string, error)
}

// feRanBefore reports whether a step has been started before, by this process or by one
// that is long gone: its directory is made just before it is launched.
func feRanBefore(stepDir string) bool {
	_, err := os.Stat(stepDir)
	return err == nil
}

// feEarlier is the terminal an earlier attempt under this run id left live, "" when
// there is none. The error is a *FeHeld when it may not be ended now, and hc's own when
// nobody could say (R32): a launch would then only fail on the name.
func (r *Runner) feEarlier(ctx context.Context, runID, agent string) (string, error) {
	finder, ok := r.Herdr.(feFinder)
	if !ok {
		return "", nil
	}
	t, err := fcAnswered(ctx, herdr.CodeAgentGone, func() (*herdr.Terminal, error) {
		return finder.FeEarlier(ctx, runID, agent)
	})()
	if err != nil {
		return "", fmt.Errorf("look for the terminal of the step's earlier attempt: %w", err)
	}
	if t == nil {
		return "", nil
	}
	if t.Status != nil && t.Status.State == "working" {
		return "", &FeHeld{ID: t.ID(), Agent: agent}
	}
	lineage, err := fcAnswered(ctx, herdr.CodeAgentGone, func() ([]string, error) { return finder.FeLineage(ctx) })()
	if err != nil {
		return "", fmt.Errorf("look whether this runs inside %s: %w", t.ID(), err)
	}
	if slices.Contains(lineage, t.ID()) {
		return "", &FeHeld{ID: t.ID(), Agent: agent, Inside: true}
	}
	return t.ID(), nil
}

// feEndEarlier ends that terminal, so that the step can be launched afresh. The backend
// closes only what bermuda started (S3.10).
func (r *Runner) feEndEarlier(ctx context.Context, runID, agent string) error {
	id, err := r.feEarlier(ctx, runID, agent)
	if err != nil || id == "" {
		return err
	}
	if err := r.Herdr.TabClose(ctx, id); err != nil {
		return fmt.Errorf("end %s, the terminal of the step's earlier attempt: %w", id, err)
	}
	return nil
}

// FeResumable reports why a flow run cannot be resumed now: a step still to be done has
// an agent of its own at work, or could not be asked about. It is for before the run's
// row is touched, so that a resume that is refused leaves the run parked as it was. A
// run that is only starting has no such step, and costs hc no question.
func (r *Runner) FeResumable(ctx context.Context, job store.Job, def flow.Flow, runID, runDir string) error {
	for _, step := range def.Steps {
		dir := StepDir(runDir, step.ID)
		if !step.IsAgent() || !feRanBefore(dir) {
			continue
		}
		if res, err := readResult(dir); err == nil && res.Status == "ok" {
			continue // a resume does not run it again
		}
		id := stepRunID(runID, step.ID, 1)
		if _, err := r.feEarlier(ctx, id, agentName(StepJob(job, step).ID, id)); err != nil {
			return fmt.Errorf("step %s: %w", step.ID, err)
		}
	}
	return nil
}
