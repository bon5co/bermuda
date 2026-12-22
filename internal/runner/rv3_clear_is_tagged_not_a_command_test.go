package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr"
	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

// RV3: "hc send" run inside an hc terminal wraps what it types into an agent as
// <hc from="t1 name">text</hc> (measured on hc 0.1.23; the sender is
// HC_TERMINAL_ID). bermuda passes its own environment on, and HC_TERMINAL_ID is
// exactly what selects this backend (S1.2 step 3), so the "/clear" that empties a
// persistent agent between runs arrives as a sentence, not as a command: the
// measured answer was "Context clear is a harness command. Nothing for me to
// run", with the conversation intact. Every run then inherits the last one's.
func TestRV3ClearReachesAPersistentAgentAsACommand(t *testing.T) {
	const runID = "20261222T100300Z-nightly"
	rig := newHCRig(t, runID)
	rig.writeResult("ok")
	name := persistentAgentName("nightly")
	term := func(turn int) string {
		return runnerTerm("t5", "live", turn, "done", map[string]string{"bermuda.run": "earlier", "bermuda.agent": name})
	}
	rig.fake.OnRPC("terminal.list", herdrtest.Replies(
		herdrtest.Result(runnerList(term(3))), // AgentGet
		herdrtest.Result(runnerList(term(3))), // /clear
		herdrtest.Result(runnerList(term(4))), // the job prompt
	)...).Contains("bermuda.agent")
	rig.fake.OnRPC("terminal.get", herdrtest.Replies(
		herdrtest.Result(term(4)), herdrtest.Result(term(5)))...)

	// hc as measured: the text an agent gets carries the caller's tag when the
	// caller is a terminal. Everything else goes to the scripted fake.
	delivered := filepath.Join(t.TempDir(), "delivered")
	hc := rig.runner.Herdr.(*herdr.HC)
	wrapper := filepath.Join(t.TempDir(), "hc")
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = send ]; then
  for text in "$@"; do :; done
  if [ -n "$HC_TERMINAL_ID" ]; then text="<hc from=\"$HC_TERMINAL_ID\">$text</hc>"; fi
  printf '%%s\n' "$text" >> '%s'
fi
exec '%s' "$@"
`, delivered, hc.Bin)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	hc.Bin = wrapper
	t.Setenv("HC_TERMINAL_ID", "t1") // bermuda (the daemon, the board, an agent) runs in t1

	job := hcJob()
	job.Persistent = true // and not KeepContext: cleared before each run
	if _, err := rig.runner.Execute(context.Background(), job, runID); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	b, err := os.ReadFile(delivered)
	if err != nil {
		t.Fatalf("nothing was sent: %v", err)
	}
	if first := strings.SplitN(string(b), "\n", 2)[0]; first != "/clear" {
		t.Errorf("the persistent agent was typed %q, want exactly /clear: anything around it makes it text and the context is never cleared", first)
	}
}
