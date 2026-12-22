package board

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdrcli"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// The a key goes through the function the command layer hands in when there is
// one, and its one line is what the board shows.
func TestV4AttachUsesTheFocusItWasGiven(t *testing.T) {
	var asked []string
	var fail error
	m := New(nil, &herdrcli.Client{Bin: "/nonexistent/herdr"}, Deps{
		FocusRun: func(_ context.Context, r store.Run) (string, error) {
			asked = append(asked, r.ID)
			return "no Herdr window: hc attach t7", fail
		},
	})
	m.focus = focusRuns
	m.runs = []store.Run{{ID: "r1", JobID: "nightly", AgentName: "bm-nightly-r1", TabID: "hc:t7", StartedAt: time.Now()}}

	msg, ok := m.focusRun()().(actionMsg)
	if !ok || msg.err != nil || msg.status != "no Herdr window: hc attach t7" {
		t.Errorf("a answered %+v, want the line it was given", msg)
	}
	fail = errors.New("hc connect: timeout")
	if msg := m.focusRun()().(actionMsg); msg.err == nil {
		t.Error("a failed look was swallowed")
	}
	if strings.Join(asked, ",") != "r1,r1" {
		t.Errorf("asked about %v", asked)
	}
}

// A run of the hc backend sits in a terminal, not in a herdr tab.
func TestV4RunDetailNamesTheTerminalOnHC(t *testing.T) {
	for tab, want := range map[string]string{"hc:t7": "terminal", "w1:t3": "herdr tab"} {
		m := New(nil, herdrcli.New(), Deps{})
		m.runDetail = &store.Run{ID: "r1", TabID: tab, StartedAt: time.Now()}
		out := m.renderRunDetail()
		if !strings.Contains(out, want) || tab == "hc:t7" && (strings.Contains(out, "herdr tab") || strings.Contains(out, "hc:t7")) {
			t.Errorf("run in %s: detail does not call it %q:\n%s", tab, want, out)
		}
	}
}
