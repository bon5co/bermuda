package main

import (
	"context"
	"testing"

	"github.com/bon5co/bermuda/v3/internal/flow"
	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/store"
)

// R32: "Any other failure is retried briefly and then fails the step or the resume with
// that error". A look that gets no answer is cut after 10 s (S1.7), which is longer than
// the 5 s a resume keeps asking, so the one failure a wedged core gives is never retried.
// The runner's side of the same ruling (fcAnswered) looks at least twice for this reason.
//
// Real deadlines, so this takes about 11 s.
func TestRV24AResumeAsksAgainAfterALookThatGotNoAnswer(t *testing.T) {
	s, fake := spcHC(t)
	fbHCSpace(fake)
	fake.OnRPC("doc.get", herdrtest.Hang(), spcDocWith(2, fbSpaceID, "FLOWS:heals:abc123"))
	rec := store.Run{ID: "r1", JobID: "heals", Flow: "heals", Outcome: "parked", Space: fbSpaceID}

	space, err := fdFlowSpace(context.Background(), s, flow.Flow{ID: "heals"}, &rec, "/w")
	if err != nil || space == nil || space.WorkspaceID != fbSpaceID {
		t.Errorf("space %+v, err %v, want the run's own space: hc answered the second look", space, err)
	}
	if n := len(fake.RPC("doc.get")); n < 2 {
		t.Errorf("hc was asked %d time(s)", n)
	}
}
