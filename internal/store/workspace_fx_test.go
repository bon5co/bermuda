package store

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr"
)

// R3: with only the real spaces known, the sweep closes real hc spaces that are
// gone and leaves every virtual space's thread alone.

func TestFXVirtualPrefixIsTheBackendsVirtualSpacePrefix(t *testing.T) {
	if HCVirtualWorkspacePrefix != herdr.VirtualSpacePrefix {
		t.Fatalf("store prefix %q, backend prefix %q", HCVirtualWorkspacePrefix, herdr.VirtualSpacePrefix)
	}
}

func TestFXRealOnlySweepClosesGoneRealSpacesAndKeepsEveryVirtualOne(t *testing.T) {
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
	goneReal := mk("hc:spa9", "gone real")
	virtualA := mk("hc:vs-nightly", "virtual a") // in no list handed over
	virtualB := mk("hc:vs-old", "virtual b")
	tui := mk("w1", "tui")
	byHand, err := s.NewThread(ctx, "by-hand", "made without a workspace")
	if err != nil {
		t.Fatal(err)
	}

	closed, err := s.FxCloseVanishedHCRealWorkspaces(ctx, []string{"hc:spa1", "hc:spa2"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(closed, ",") != goneReal.ID {
		t.Fatalf("closed %v, want only the gone real space's thread %s", closed, goneReal.ID)
	}
	open := openIDs(t, s)
	for _, keep := range []string{aliveReal.ID, virtualA.ID, virtualB.ID, tui.ID, byHand.ID, GlobalThread} {
		found := false
		for _, id := range open {
			found = found || id == keep
		}
		if !found {
			t.Errorf("thread %s was closed; open = %v", keep, open)
		}
	}
}

// The other side: the full sweep still closes a virtual space that is gone, so
// the exemption belongs to the real-only one.
func TestFXFullSweepStillClosesAGoneVirtualSpace(t *testing.T) {
	s := newThread(t)
	ctx := context.Background()
	gone, err := s.EnsureWorkspaceThread(ctx, "hc:vs-old", "virtual")
	if err != nil {
		t.Fatal(err)
	}
	closed, err := s.CloseVanishedHCWorkspaces(ctx, []string{"hc:spa1"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(closed)
	if strings.Join(closed, ",") != gone.ID {
		t.Fatalf("closed %v, want %s", closed, gone.ID)
	}
}

// The prefix must be at the start, as for the full sweep: "xhc:vs-1" is nothing
// of ours, and "hc:vs" with no dash is a real space whose id happens to start so.
func TestFXRealOnlySweepJudgesThePrefixAtTheStartAndWithTheDash(t *testing.T) {
	s := newThread(t)
	ctx := context.Background()
	other, err := s.EnsureWorkspaceThread(ctx, "xhc:vs-1", "not ours")
	if err != nil {
		t.Fatal(err)
	}
	odd, err := s.EnsureWorkspaceThread(ctx, "hc:vsx", "real space called vsx")
	if err != nil {
		t.Fatal(err)
	}
	closed, err := s.FxCloseVanishedHCRealWorkspaces(ctx, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(closed, ",") != odd.ID {
		t.Fatalf("closed %v, want only %s (a real space; xhc:vs-1 is not an hc id)", closed, odd.ID)
	}
	for _, id := range openIDs(t, s) {
		if id == odd.ID {
			t.Errorf("thread %s should be closed", odd.ID)
		}
	}
	_ = other
}
