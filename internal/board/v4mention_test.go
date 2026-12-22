package board

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bon5co/bermuda/v4/internal/herdrcli"
	"github.com/bon5co/bermuda/v4/internal/mention"
)

// An @name typed on the board goes to the agents the command layer hands in. The
// board's own client is the older herdr's, which on the Herdr app is not there to
// be asked: the message was posted and nobody was told.
func TestV4MentionTypedOnTheBoardUsesTheHerdItWasGiven(t *testing.T) {
	m := newTestModel(t)
	h := newFakeHerd(mention.Agent{Target: "hc:t9", Name: "ada"})
	m.herdr = &herdrcli.Client{Bin: "/nonexistent/herdr"}
	m.deps.Herd = h

	m.press(t, "4")
	m.press(t, "i")
	m.typeText(t, "@ada the widget is ready")
	m.apply(t, tea.KeyMsg{Type: tea.KeyCtrlS})

	if got, want := h.sent["hc:t9"], "[thread global] "+m.composeAs()+": @ada the widget is ready"; got != want {
		t.Errorf("the agent was told %q, want %q", got, want)
	}
	if want := "posted to global as " + m.composeAs() + " · told ada (hc:t9)"; m.status != want {
		t.Errorf("the board says %q, want %q", m.status, want)
	}
}
