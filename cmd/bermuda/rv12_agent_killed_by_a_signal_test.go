package main

import (
	"context"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/store"
)

// R21: "Reconcile ends a finished terminal's run as done only when the program
// exited by itself." A program a signal ended did not: this is what hc 0.1.23
// answers for one ended with kill -9 (the out-of-memory killer does the same). It
// calls the reason "exited" and names the signal beside it; "signaled" it keeps for
// terminals started with --keep, which bermuda never does.
func TestRV12AnAgentKilledByASignalIsNotDone(t *testing.T) {
	for name, term := range map[string]string{
		"SIGKILL": `{"address":"t5","state":"finished","cwd":"/w","turn":0,"status":null,"reason":"exited","exit_code":null,"signal":9,"labels":{"bermuda.run":"r1"}}`,
		"SIGTERM": `{"address":"t5","state":"finished","cwd":"/w","turn":0,"status":null,"reason":"exited","exit_code":null,"signal":15,"labels":{"bermuda.run":"r1"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			h, fake := rhcBackend(t)
			fake.OnRPC("terminal.get", herdrtest.Result(term))
			rhcPut(t, s, store.Run{ID: "r1", JobID: "j", AgentName: "bm-j-r1", TabID: "hc:t5"})
			if _, err := reconcileRuns(context.Background(), s, h); err != nil {
				t.Fatal(err)
			}
			if r := rhcGet(t, s, "r1"); r.Outcome != "parked" || r.ParkReason != "orphaned" {
				t.Errorf("run is %s/%s (%q), want parked/orphaned: it was cut off and wrote no result", r.Outcome, r.ParkReason, r.Note)
			}
		})
	}
}
