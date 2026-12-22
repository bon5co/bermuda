package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/runner"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// R10: a run's row says where its agent is as soon as there is one. The shape
// that matters is a supervisor killed while the agent still works: the row is
// "running", and it already carries the tab and the agent name, which a reconcile
// (or a person) needs to find the agent again.

// fxRunning is the one row a store holds for a run, or nil.
func fxRunRow(t *testing.T, s *store.Store, jobID string) *store.Run {
	t.Helper()
	runs, err := s.JobRuns(context.Background(), jobID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) == 0 {
		return nil
	}
	if len(runs) != 1 {
		t.Fatalf("%d rows for one run: %+v", len(runs), runs)
	}
	return &runs[0]
}

func TestFXExecutePromptPutsTheTabAndAgentOnTheRunningRowBeforeTheAgentFinishes(t *testing.T) {
	fake := thrEnv(t, "")
	t.Setenv("HOME", t.TempDir())
	// The anchor list and the agent lookup, the bermuda space, the launch, and an
	// agent that never answers its prompt: the agent is still working for as long
	// as the test looks.
	fake.OnRPC("terminal.list", thrTerminals()).Contains("bermuda.anchor")
	fake.OnRPC("terminal.list", thrTerminals(
		`{"address":"t5","state":"live","cwd":"/w","parent":null,"labels":{"bermuda.agent":"x"},"status":{"app":"claude-code","state":"idle"},"turn":0}`,
	)).Contains("bermuda.agent")
	fake.OnRPC("terminal.get", herdrtest.Result(
		`{"address":"t5","state":"live","cwd":"/w","parent":null,"labels":{},"status":{"app":"claude-code","state":"idle"},"turn":0}`))
	fake.OnRPC("doc.set", herdrtest.Result(`{"version":9}`))
	fake.OnCLI("run", herdrtest.Out(`{"address":"t5","agent":"env","cwd":"/w","name":"x","state":"live","turn":0}`))
	fake.OnCLI("send", herdrtest.Hang())

	s, err := openStore()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	job := store.Job{ID: "nightly", Name: "nightly", Prompt: "do it", CWD: t.TempDir(), Kind: "claude"}
	if err := s.PutJob(context.Background(), job); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type outcome struct {
		run *runner.Run
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		run, err := executePrompt(ctx, s, job, "manual")
		done <- outcome{run, err}
	}()

	// The row gets its tab while the prompt is still hanging in hc send.
	var row *store.Run
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if row = fxRunRow(t, s, "nightly"); row != nil && row.TabID != "" {
			break
		}
		select {
		case o := <-done:
			t.Fatalf("executePrompt returned early: %+v, %v", o.run, o.err)
		default:
		}
		time.Sleep(20 * time.Millisecond)
	}
	if row == nil || row.TabID == "" {
		t.Fatalf("no running row with a tab id after 20s: %+v", row)
	}
	for time.Now().Before(deadline) && len(fake.CLI("send")) == 0 {
		time.Sleep(20 * time.Millisecond)
	}
	if len(fake.CLI("send")) == 0 {
		t.Fatal("the prompt was never sent, so the agent is not the one being waited on")
	}
	row = fxRunRow(t, s, "nightly")
	if row.Outcome != "running" || row.EndedAt != nil {
		t.Errorf("row %+v: want it still running while the agent works", row)
	}
	if row.TabID != "hc:t5" {
		t.Errorf("row.TabID = %q, want hc:t5", row.TabID)
	}
	if !strings.HasPrefix(row.AgentName, "bm-nightly-") {
		t.Errorf("row.AgentName = %q, want the run's agent name", row.AgentName)
	}
	select {
	case o := <-done:
		t.Fatalf("executePrompt returned while the agent was still working: %+v, %v", o.run, o.err)
	default:
	}

	// The supervisor going away ends the call. Its final write goes through the
	// same cancelled context and does not land, so the row stays "running": the
	// state reconcile starts from, and now it still names the tab and the agent.
	cancel()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("executePrompt did not return after its context was cancelled")
	}
	if row := fxRunRow(t, s, "nightly"); row == nil || row.TabID != "hc:t5" || !strings.HasPrefix(row.AgentName, "bm-nightly-") {
		t.Errorf("row after the supervisor went away: %+v, want the tab and agent it was given at launch", row)
	}
}
