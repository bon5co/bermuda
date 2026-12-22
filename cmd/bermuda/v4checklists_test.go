package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/checklist"
	"github.com/bon5co/bermuda/v4/internal/improve"
)

// What needs_you counts has to be in the snapshot: a checklist waiting on a person is
// listed even when more than the bound were touched since.
func TestV4BoardJSONListsEveryChecklistThatWaits(t *testing.T) {
	boardJSONEnv(t)
	at := time.Now().Add(-48 * time.Hour)
	page := func(title string, e checklist.Entry, when time.Time) {
		p, err := checklist.New(checkDir(), title, "", when)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := checklist.Add(p.Path, e); err != nil {
			t.Fatal(err)
		}
	}
	page("Old and waiting", checklist.Entry{Text: "approve it", BlockedOn: "sam"}, at)
	for i := range boardJSONChecklists + 5 {
		page(fmt.Sprintf("Newer %d", i), checklist.Entry{Text: "do it"}, at.Add(time.Duration(i+1)*time.Hour/2))
	}
	snap := snapshotNow(t)
	waiting := 0
	for _, c := range snap.Checklists {
		waiting += c.Blocked
	}
	if snap.NeedsYou != 1 || waiting != 1 {
		t.Errorf("needs_you = %d, waiting items in the %d lists shown = %d, want 1 and 1", snap.NeedsYou, len(snap.Checklists), waiting)
	}
	if len(snap.Checklists) > boardJSONChecklists+1 {
		t.Errorf("%d lists shown, want the bound plus the waiting one", len(snap.Checklists))
	}
}

// A reader can draw the whole page: what is ticked is there too, with its place.
func TestV4BoardJSONHasTickedItemsAndLessons(t *testing.T) {
	dir := boardJSONEnv(t)
	p, err := checklist.New(checkDir(), "Ship the widget", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"build it", "test it", "ship it"} {
		if _, err := checklist.Add(p.Path, checklist.Entry{Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := checklist.Set(p.Path, "test it", true); err != nil {
		t.Fatal(err)
	}
	if _, err := improve.Write(improve.Dir(dir), improve.Entry{Kind: improve.Recovery, Repo: "acme/widget",
		Branch: "main", Topic: "Cache", Body: "Clear it first."}); err != nil {
		t.Fatal(err)
	}
	snap := snapshotNow(t)
	c := snap.Checklists[0]
	if len(c.Open) != 2 || len(c.Ticked) != 1 || c.Ticked[0].Text != "test it" || c.Ticked[0].Index != 2 {
		t.Errorf("open %+v, ticked %+v, want test it ticked as item 2", c.Open, c.Ticked)
	}
	if len(snap.Improve) != 1 || snap.Improve[0].Kind != improve.Recovery || snap.Totals.Improve != 1 {
		t.Errorf("improve %+v, total %d", snap.Improve, snap.Totals.Improve)
	}
}
