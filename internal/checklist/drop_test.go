package checklist

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A dropped item leaves the count and keeps its number, on both kinds of page, and
// Set brings it back.
func TestDropKeepsTheNumbersAndLeavesTheCount(t *testing.T) {
	branch, err := NewBranch(t.TempDir(), "Ship the widget", "", "acme/widget", "main", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := New(t.TempDir(), "Ship the widget", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for name, path := range map[string]string{"branch": branch.Path, "legacy": legacy.Path} {
		t.Run(name, func(t *testing.T) {
			for _, e := range []Entry{{Text: "build it"}, {Text: "ask for a key", BlockedOn: "sam"}, {Text: "ship it"}} {
				if _, err := Add(path, e); err != nil {
					t.Fatal(err)
				}
			}
			it, changed, err := Drop(path, "2")
			if err != nil || !changed || !it.Dropped || it.Box() != "[-]" {
				t.Fatalf("Drop = %+v, %v, %v", it, changed, err)
			}
			if _, changed, _ := Drop(path, "2"); changed {
				t.Error("dropping it twice says it changed twice")
			}
			l, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := l.Counts().Line(); got != "0/2 done, 1 dropped" {
				t.Errorf("counts %q", got)
			}
			if third, err := l.Find("3"); err != nil || third.Text != "ship it" {
				t.Errorf("item 3 is %q, %v", third.Text, err)
			}
			if _, _, err := Set(path, "2", false); err != nil {
				t.Fatal(err)
			}
			if l, _ = Load(path); l.Counts().Line() != "0/3 done, 1 blocked on sam" {
				t.Errorf("after untick: %q", l.Counts().Line())
			}
		})
	}
}

// With everything else ticked, a page with a dropped item has nothing open.
func TestDropFinishesAPage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "page.md")
	if err := os.WriteFile(path, []byte("# Page\n\n- [x] one\n- [-] two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c := l.Counts(); c.Open() != 0 || c.Total != 1 {
		t.Errorf("counts %+v", c)
	}
}

// The board's toggle opens a dropped item again rather than ticking it.
func TestToggleReopensADroppedItem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "page.md")
	if err := os.WriteFile(path, []byte("# Page\n\n- [-] two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if it, err := Toggle(path, l.Items[0], l.Revision); err != nil || !it.Open() {
		t.Fatalf("Toggle = %+v, %v", it, err)
	}
	if data, _ := os.ReadFile(path); !strings.Contains(string(data), "- [ ] two") {
		t.Errorf("page is %q", data)
	}
}
