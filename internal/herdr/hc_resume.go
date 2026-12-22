package herdr

import (
	"context"
	"slices"
)

// FeEarlier finds the live terminal an earlier attempt under this very run id left
// behind (R35): it carries both the run's label and the agent's. nil means that hc
// answered and there is none. A terminal that only holds the agent's name is somebody
// else's and is not found.
func (h *HC) FeEarlier(ctx context.Context, runID, agent string) (*Terminal, error) {
	terms, err := h.ListTerminals(ctx, ListOpts{Labels: map[string]string{LabelRun: runID, LabelAgent: agent}})
	if err != nil {
		return nil, err
	}
	for _, t := range terms {
		if t.Live() && t.Address != "" && t.Labels[LabelRun] == runID && t.Labels[LabelAgent] == agent {
			return &t, nil
		}
	}
	return nil, nil
}

// FeLineage is the terminal this process runs in and those it was started from,
// innermost first, as "hc:tN"; empty outside hc. Ending any of them ends this process
// with it, unless one on the way was started to outlive its parent (R36).
//
// It is read from one listing, finished terminals included so that no link is missing.
func (h *HC) FeLineage(ctx context.Context) ([]string, error) {
	self := SelfID(NameHC)
	if self == "" {
		return nil, nil
	}
	terms, err := h.ListTerminals(ctx, ListOpts{All: true})
	if err != nil {
		return nil, err
	}
	parent := make(map[string]string, len(terms))
	for _, t := range terms {
		parent[t.ID()] = HCID(t.Parent)
	}
	var out []string
	for id := self; id != "" && !slices.Contains(out, id); id = parent[id] {
		out = append(out, id)
	}
	return out, nil
}
