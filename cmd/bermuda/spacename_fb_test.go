package main

import (
	"context"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v3/internal/herdr"
	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/store"
)

// R14 at the command layer: the thread of a space nobody named is called what
// herdr-app calls the space, and the SPACE column says the same.
func TestFBThreadOfAnUnnamedSpaceIsCalledWhatHerdrAppCallsIt(t *testing.T) {
	fake := thrEnv(t, "t1")
	where := func(name string) string {
		return thrAgentJSON("t1", "/w", `"where":"`+name+` / 1"`)
	}
	fake.OnRPC("terminal.get", herdrtest.Result(where("api / v2"))).Contains(`"t1"`)
	fake.OnRPC("terminal.list", thrTerminals(where("api / v2")))

	id := workspaceThread(context.Background())
	if id != "api-v2" {
		t.Fatalf("the thread is %q, want api-v2 (herdr-app shows the space as \"api / v2\")", id)
	}
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// The first terminal moves somewhere else and herdr-app renames the space with
	// it. Today's rule for a renamed space: the thread keeps its id, the column shows
	// the new name.
	herdr.ResetShared()
	fake.OnRPC("terminal.list", thrTerminals(where("website")))
	d := &daemon{store: s}
	d.syncWorkspaceThreads(context.Background())
	if th, err := s.ThreadForWorkspace(context.Background(), "hc:spa1"); err != nil || th == nil || th.ID != "api-v2" {
		t.Errorf("thread %+v (%v), want api-v2 kept", th, err)
	}
	if got := workspaceLabels(context.Background())["hc:spa1"]; got != "website" {
		t.Errorf("the SPACE column says %q, want website", got)
	}
}

// The daemon opens threads for spaces nobody has spoken in, under the same name.
func TestFBDaemonNamesAnUnnamedSpacesThreadLikeHerdrApp(t *testing.T) {
	fake := thrEnv(t, "")
	fake.OnRPC("terminal.list", thrTerminals(thrAgentJSON("t2", "/w", `"where":"RaphaelOS / 1"`)))
	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	(&daemon{store: s}).syncWorkspaceThreads(context.Background())
	th, err := s.ThreadForWorkspace(context.Background(), "hc:spa1")
	if err != nil || th == nil || th.ID != store.SlugThread("RaphaelOS") || !strings.Contains(th.About, "RaphaelOS") {
		t.Errorf("thread %+v (%v), want raphaelos", th, err)
	}
}
