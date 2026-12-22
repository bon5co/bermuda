package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The Herdr app has spaces, not workspaces, and what thread list shows and what a
// refused write says are read by people who have only the app.
func TestV4HCThreadsSpeakOfSpaces(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id, want := range map[string][2]string{
		"hc:sp1": {"the Acme Widget space", "a space nobody named"},
		"w1":     {"the Acme Widget workspace", "a workspace nobody labelled"},
	} {
		named, err := s.EnsureWorkspaceThread(ctx, id, "Acme Widget")
		if err != nil {
			t.Fatal(err)
		}
		bare, err := s.EnsureWorkspaceThread(ctx, id+"b", "")
		if err != nil {
			t.Fatal(err)
		}
		if named.About != want[0] || bare.About != want[1] {
			t.Errorf("%s: about %q and %q, want %q", id, named.About, bare.About, want)
		}
	}

	th, err := s.EnsureWorkspaceThread(ctx, "hc:sp1", "Acme Widget")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CloseVanishedHCWorkspaces(ctx, []string{"hc:sp1b"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.whyNotWritable(ctx, th.ID); err == nil || !strings.Contains(err.Error(), "its space is gone") {
		t.Errorf("err = %v, want it to say the space is gone", err)
	}
}
