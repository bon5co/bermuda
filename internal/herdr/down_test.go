package herdr

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// With nothing to talk to, every call carries the selection error. Launch words
// it as the TUI client does when it cannot open a tab, because the runner writes
// the text into the run record: "create tab: ..." with no Launched.
func TestDownReturnsTheSelectionErrorEverywhere(t *testing.T) {
	ctx := context.Background()
	d := Down(ErrNoHerdr)
	if d.Name() != "none" {
		t.Errorf("Name = %q", d.Name())
	}
	l, err := d.Launch(ctx, LaunchSpec{})
	if l != nil || err == nil || !strings.HasPrefix(err.Error(), "create tab: ") || !errors.Is(err, ErrNoHerdr) {
		t.Errorf("Launch = %v, %v", l, err)
	}
	for name, err := range map[string]error{
		"AgentNotify":    d.AgentNotify(ctx, "x", "y"),
		"AgentRename":    d.AgentRename(ctx, "x", "y"),
		"AgentClearName": d.AgentClearName(ctx, "x"),
		"AgentWait":      d.AgentWait(ctx, "x", time.Second),
		"TabClose":       d.TabClose(ctx, "x"),
		"TabRename":      d.TabRename(ctx, "x", "y"),
		"WorkspaceClose": d.WorkspaceClose(ctx, "x"),
	} {
		if !errors.Is(err, ErrNoHerdr) {
			t.Errorf("%s = %v, want the selection error", name, err)
		}
	}
	if _, err := d.AgentList(ctx); !errors.Is(err, ErrNoHerdr) {
		t.Errorf("AgentList = %v", err)
	}
	if _, err := d.WorkspaceList(ctx); !errors.Is(err, ErrNoHerdr) {
		t.Errorf("WorkspaceList = %v", err)
	}
	if _, err := d.PaneList(ctx, ""); !errors.Is(err, ErrNoHerdr) {
		t.Errorf("PaneList = %v", err)
	}
}
