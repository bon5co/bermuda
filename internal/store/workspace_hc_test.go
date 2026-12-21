package store

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr"
)

// The two backends share one store, so a sweep for one must not read the other's
// threads as gone. A TUI list cannot contain an hc space, and an hc list cannot
// contain a TUI workspace: each would close every thread of the other every tick.

func openIDs(t *testing.T, s *Store) []string {
	t.Helper()
	threads, err := s.Threads(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, th := range threads {
		ids = append(ids, th.ID)
	}
	sort.Strings(ids)
	return ids
}

// The prefix the store holds is the one the hc backend hands out.
func TestHCWorkspacePrefixIsTheBackendsIDPrefix(t *testing.T) {
	if HCWorkspacePrefix != herdr.IDPrefix {
		t.Fatalf("store prefix %q, backend prefix %q", HCWorkspacePrefix, herdr.IDPrefix)
	}
}

// S1.5 / S2.10: the TUI sweep never closes an hc thread, whatever its live list.
func TestTUISweepNeverClosesAnHCThread(t *testing.T) {
	s := newThread(t)
	ctx := context.Background()
	tui, err := s.EnsureWorkspaceThread(ctx, "w1", "TUI Space")
	if err != nil {
		t.Fatal(err)
	}
	real, err := s.EnsureWorkspaceThread(ctx, "hc:spa1", "Real Space")
	if err != nil {
		t.Fatal(err)
	}
	virtual, err := s.EnsureWorkspaceThread(ctx, "hc:vs-flow", "Flow")
	if err != nil {
		t.Fatal(err)
	}

	// An empty list and a list of only TUI ids: neither mentions an hc space.
	for _, live := range [][]string{{}, {"w1"}, {"w9"}} {
		closed, err := s.CloseVanishedWorkspaces(ctx, live, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range closed {
			if id == real.ID || id == virtual.ID {
				t.Fatalf("the TUI sweep with live %v closed the hc thread %s", live, id)
			}
		}
	}
	open := strings.Join(openIDs(t, s), ",")
	if !strings.Contains(open, real.ID) || !strings.Contains(open, virtual.ID) {
		t.Errorf("open threads = %s, want both hc threads still open", open)
	}
	if strings.Contains(open, tui.ID) {
		t.Errorf("open threads = %s, the TUI thread of a vanished workspace should have closed", open)
	}
}

// S2.10: the hc sweep is prefix-scoped: it closes hc threads that are not live and
// nothing else.
func TestHCSweepClosesOnlyVanishedHCThreads(t *testing.T) {
	s := newThread(t)
	ctx := context.Background()
	mk := func(ws, label string) Thread {
		th, err := s.EnsureWorkspaceThread(ctx, ws, label)
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	aliveReal := mk("hc:spa1", "alive real")
	aliveVirtual := mk("hc:vs-flow", "alive virtual")
	goneReal := mk("hc:spa2", "gone real")
	goneVirtual := mk("hc:vs-old", "gone virtual")
	tui := mk("w1", "tui")
	byHand, err := s.NewThread(ctx, "by-hand", "made without a workspace")
	if err != nil {
		t.Fatal(err)
	}

	closed, err := s.CloseVanishedHCWorkspaces(ctx, []string{"hc:spa1", "hc:vs-flow"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(closed)
	want := []string{goneReal.ID, goneVirtual.ID}
	sort.Strings(want)
	if strings.Join(closed, ",") != strings.Join(want, ",") {
		t.Fatalf("closed %v, want %v", closed, want)
	}
	open := openIDs(t, s)
	for _, keep := range []string{aliveReal.ID, aliveVirtual.ID, tui.ID, byHand.ID, GlobalThread} {
		found := false
		for _, id := range open {
			found = found || id == keep
		}
		if !found {
			t.Errorf("thread %s was closed; open = %v", keep, open)
		}
	}
}

// Only threads whose workspace id carries the prefix are considered: a TUI
// workspace id that merely contains "hc" is not one.
func TestHCSweepPrefixMustBeAtTheStart(t *testing.T) {
	s := newThread(t)
	ctx := context.Background()
	for _, ws := range []string{"whc:1", "xhc:spa1", "HC:spa1", "hc-spa1", "h"} {
		if _, err := s.EnsureWorkspaceThread(ctx, ws, "ws "+ws); err != nil {
			t.Fatal(err)
		}
	}
	closed, err := s.CloseVanishedHCWorkspaces(ctx, nil, time.Now())
	if err != nil || len(closed) != 0 {
		t.Fatalf("closed %v, %v; none of those ids is an hc id", closed, err)
	}
}

// Blank ids in the live list are ignored, and ids are compared trimmed.
func TestHCSweepIgnoresBlankAndPaddedLiveIDs(t *testing.T) {
	s := newThread(t)
	ctx := context.Background()
	th, err := s.EnsureWorkspaceThread(ctx, "hc:spa1", "one")
	if err != nil {
		t.Fatal(err)
	}
	closed, err := s.CloseVanishedHCWorkspaces(ctx, []string{"", "  ", " hc:spa1 "}, time.Now())
	if err != nil || len(closed) != 0 {
		t.Fatalf("closed %v, %v; the padded id names a live space (%s)", closed, err, th.ID)
	}
}

// A held lease skips that thread and does not fail the hc sweep either.
func TestHCSweepToleratesAHeldResource(t *testing.T) {
	s := newThread(t)
	ctx := context.Background()
	held, err := s.EnsureWorkspaceThread(ctx, "hc:spa1", "held")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ThreadClaim(ctx, ClaimRequest{Resource: "browser", By: Identity{Name: "ada"}, Thread: held.ID, TTL: time.Hour}); err != nil {
		t.Fatal(err)
	}
	other, err := s.EnsureWorkspaceThread(ctx, "hc:spa2", "tidy me")
	if err != nil {
		t.Fatal(err)
	}
	closed, err := s.CloseVanishedHCWorkspaces(ctx, []string{}, time.Now())
	if err != nil {
		t.Fatalf("the sweep failed over a held resource: %v", err)
	}
	if len(closed) != 1 || closed[0] != other.ID {
		t.Fatalf("closed %v, want only %q", closed, other.ID)
	}
}
