package main

import (
	"context"
	"testing"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
)

// A resume goes on in the space the run recorded, and opens a new one only when that
// one has gone (S4.2: an unknown id is the "no such workspace" class). One look that
// failed, because the core was restarting or slow, is not that answer. Taking it for
// one gives the run a second space and forgets the first: nothing names it any more,
// so "bermuda flow close" cannot reach it, and a virtual space has no window a person
// could close instead (R15).
func TestRV16OneFailedLookDoesNotAbandonARunsSpace(t *testing.T) {
	for name, failed := range map[string]herdrtest.Reply{
		"core restarting":     herdrtest.RPCError("unavailable", "core is restarting"),
		"control: no failure": spcDocWith(2, fbSpaceID, "FLOWS:heals:abc123 · parked verify (step_failed)"),
	} {
		t.Run(name, func(t *testing.T) {
			s, fake := spcHC(t)
			rec := fbParkedRow(t, s, fbSpaceID, "parked")
			fake.OnRPC("doc.get", failed, spcDocWith(2, fbSpaceID, "FLOWS:heals:abc123 · parked verify (step_failed)"))
			fake.OnRPC("doc.set", herdrtest.Result(`{"version":3}`))
			fake.OnRPC("terminal.list", spcTermsReply())
			fake.OnCLI("run", herdrtest.Out(`{"address":"t9"}`))

			var space string
			captureStderr(t, func() {
				if got := openFlowSpace(context.Background(), s, spcFlowDef(), &rec, "/w"); got != nil {
					space = got.WorkspaceID
				}
			})
			if n := len(fake.CLI("run")); n != 0 || rec.Space != fbSpaceID {
				t.Errorf("the run now works in %q and its row names %q; its own space %s, with the evidence of the park in it, is still there and nothing names it",
					space, rec.Space, fbSpaceID)
			}
		})
	}
}
