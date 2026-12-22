package herdr

import (
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

func TestSharedReusesTheSelectionWhileTheEnvironmentHolds(t *testing.T) {
	isolate(t)
	t.Setenv("HERDR_BIN_PATH", "/x/herdr")
	a, b := Shared(), Shared()
	if a != b {
		t.Fatal("two calls built two backends")
	}
	if _, ok := a.(*herdrcli.Client); !ok {
		t.Fatalf("Shared() is %T, want the TUI client", a)
	}
}

// A changed environment is a new selection, which is also what keeps one test's
// answer out of the next.
func TestSharedReselectsWhenTheEnvironmentChanges(t *testing.T) {
	isolate(t)
	t.Setenv("HERDR_BIN_PATH", "/x/herdr")
	first := Shared()
	t.Setenv("HERDR_BIN_PATH", "")
	t.Setenv("HC_TERMINAL_ID", "t3")
	second := Shared()
	if first == second {
		t.Fatal("environment changed, selection did not")
	}
	if second.Name() != "hc" {
		t.Fatalf("Shared() is %s, want hc", second.Name())
	}
}

// Never nil, and never a typed nil: callers test the interface for nil.
func TestSharedWhenNothingAnswersIsADownBackendWithTheReason(t *testing.T) {
	isolate(t)
	b := Shared()
	if b == nil {
		t.Fatal("Shared() returned nil")
	}
	_, err := b.AgentList(t.Context())
	if err == nil || !strings.Contains(err.Error(), "no herdr found") {
		t.Fatalf("AgentList on a down backend = %v, want the selection error", err)
	}
	if _, err := b.AgentGet(t.Context(), "x"); err == nil {
		t.Error("AgentGet on a down backend succeeded")
	}
	if got, err := b.Launch(t.Context(), LaunchSpec{}); got != nil || err == nil {
		t.Errorf("Launch on a down backend = %v, %v", got, err)
	}
}

func TestSharedInvalidBackendEnvIsDownWithTheMessage(t *testing.T) {
	isolate(t)
	t.Setenv("BERMUDA_HERDR", "HC")
	err := Shared().TabClose(t.Context(), "t1")
	if err == nil || !strings.Contains(err.Error(), "BERMUDA_HERDR") {
		t.Fatalf("err = %v", err)
	}
}
