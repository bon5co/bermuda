package herdr

import (
	"context"
	"strings"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// Closing a space from a shell inside it (R15: a parked run's evidence tab is one).
// Ending that terminal ends the process doing the closing, so it goes last.
func TestFBWorkspaceCloseEndsItsOwnTerminalLast(t *testing.T) {
	lab := map[string]string{"bermuda.space": "hc:vs-flow", "bermuda.owned": "1"}
	setup := func(t *testing.T) (*HC, *herdrtest.Fake) {
		h, fake := fastHC(t)
		t.Setenv("HC_TERMINAL_ID", "t1")
		fake.OnRPC("terminal.list", spcTermList(spcTerm("t1", "live", lab), spcTerm("t2", "live", lab)))
		fake.OnRPC("terminal.get", herdrtest.Result(spcTerm("t1", "live", lab))).Contains(`"t1"`)
		fake.OnRPC("terminal.get", herdrtest.Result(spcTerm("t2", "live", lab))).Contains(`"t2"`)
		fake.OnCLI("kill", herdrtest.Out("{}"))
		fake.OnCLI("rm", herdrtest.Out("{}"))
		fake.OnRPC("doc.get", herdrtest.Result(spcDocAt(4, map[string]string{"hc:vs-flow": spcEntryJSON("Flow", "/f")})))
		fake.OnRPC("doc.set", herdrtest.Result(`{"version":5}`))
		return h, fake
	}
	order := func(fake *herdrtest.Fake) string {
		var out []string
		for _, c := range fake.Calls() {
			switch {
			case c.RPC && c.Method == "doc.set":
				out = append(out, "doc.set")
			case !c.RPC && c.Args[0] == "kill":
				out = append(out, c.Line())
			}
		}
		return strings.Join(out, ", ")
	}

	t.Run("after the others and the entry", func(t *testing.T) {
		h, fake := setup(t)
		if err := h.WorkspaceClose(context.Background(), "hc:vs-flow"); err != nil {
			t.Fatal(err)
		}
		if got, want := order(fake), "kill t2, doc.set, kill t1"; got != want {
			t.Errorf("order %q, want %q", got, want)
		}
	})
	t.Run("not at all when another will not go", func(t *testing.T) {
		h, fake := setup(t)
		fake.OnCLI("kill t2", herdrtest.CLIError("unavailable", "busy"))
		if err := h.WorkspaceClose(context.Background(), "hc:vs-flow"); err == nil {
			t.Error("want the failure reported")
		}
		if got, want := order(fake), "kill t2"; got != want {
			t.Errorf("order %q, want %q: the close has to stay repeatable from here", got, want)
		}
	})
	t.Run("and the space being gone is still said", func(t *testing.T) {
		h, fake := setup(t)
		fake.OnRPC("doc.get", herdrtest.Result(spcNoDoc))
		if err := h.WorkspaceClose(context.Background(), "hc:vs-flow"); !herdrcli.Code(err, CodeWorkspaceGone) {
			t.Errorf("err = %v, want the gone class", err)
		}
		if got, want := order(fake), "kill t2, kill t1"; got != want {
			t.Errorf("order %q, want %q", got, want)
		}
	})
}
