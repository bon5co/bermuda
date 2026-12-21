package herdr

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

func mustSelect(t *testing.T) Selection {
	t.Helper()
	sel, err := Select()
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	return sel
}

// S1.2 step 1: BERMUDA_HERDR pins the backend over everything else.
// S1.2 gives each probe 2 s. A test that shrinks ProbeTimeout must not hide a
// change to the real number.
func TestProbeTimeoutDefaultIsTwoSeconds(t *testing.T) {
	if DefaultProbeTimeout != 2*time.Second {
		t.Fatalf("DefaultProbeTimeout = %s, want 2s (S1.2 steps 5 and 6)", DefaultProbeTimeout)
	}
}

func TestSelectStep1EnvPinsTheBackend(t *testing.T) {
	isolate(t)
	t.Setenv("HC_TERMINAL_ID", "t1")
	t.Setenv("BERMUDA_HERDR", "tui")
	sel := mustSelect(t)
	if sel.Name != "tui" || sel.Reason != "BERMUDA_HERDR=tui" {
		t.Fatalf("got %s, want tui pinned by BERMUDA_HERDR over HC_TERMINAL_ID", sel)
	}
	if _, ok := sel.Backend.(*herdrcli.Client); !ok {
		t.Errorf("tui backend is %T, want the herdr client", sel.Backend)
	}

	t.Setenv("HERDR_BIN_PATH", "/x/herdr")
	t.Setenv("BERMUDA_HERDR", "hc")
	sel = mustSelect(t)
	if sel.Name != "hc" || sel.Reason != "BERMUDA_HERDR=hc" {
		t.Fatalf("got %s, want hc pinned by BERMUDA_HERDR over HERDR_BIN_PATH", sel)
	}
	if _, ok := sel.Backend.(*HC); !ok {
		t.Errorf("hc backend is %T", sel.Backend)
	}
}

// Anything but exactly "tui" or "hc" is an error that names the allowed values
// (RULING from the orchestrator: "HC" and "Tui" are errors, only "" is unset).
func TestSelectStep1RejectsAnyOtherValue(t *testing.T) {
	for _, bad := range []string{"HC", "Tui", "TUI", "herdr", "core", "1", " hc", "hc ", "tui,hc", "  "} {
		t.Run(bad, func(t *testing.T) {
			isolate(t)
			t.Setenv("HERDR_BIN_PATH", "/x/herdr") // a later step would have answered
			t.Setenv("BERMUDA_HERDR", bad)
			sel, err := Select()
			if err == nil {
				t.Fatalf("Select accepted BERMUDA_HERDR=%q as %s", bad, sel)
			}
			for _, want := range []string{"BERMUDA_HERDR", "tui", "hc"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not mention %q", err, want)
				}
			}
			if errors.Is(err, ErrNoHerdr) {
				t.Error("an invalid value reported as nothing answering")
			}
		})
	}
}

func TestSelectStep1EmptyCountsAsUnset(t *testing.T) {
	isolate(t)
	t.Setenv("BERMUDA_HERDR", "")
	t.Setenv("HC_TERMINAL_ID", "t1")
	sel := mustSelect(t)
	if sel.Name != "hc" || sel.Reason != "HC_TERMINAL_ID is set" {
		t.Fatalf("got %s, want the rules below step 1 to decide", sel)
	}
}

// S1.2 step 2: HERDR_BIN_PATH set -> tui, even from inside an hc terminal.
// Every existing test pins it, which is what keeps them off a real core.
func TestSelectStep2HerdrBinPathMeansTUI(t *testing.T) {
	isolate(t)
	t.Setenv("HERDR_BIN_PATH", "/opt/herdr/bin/herdr")
	t.Setenv("HC_TERMINAL_ID", "t1")
	t.Setenv("HERDR_PANE_ID", "w1R:pA")
	sel := mustSelect(t)
	if sel.Name != "tui" || sel.Reason != "HERDR_BIN_PATH is set" {
		t.Fatalf("got %s", sel)
	}
	if c := sel.Backend.(*herdrcli.Client); c.Bin != "/opt/herdr/bin/herdr" {
		t.Errorf("tui client binary = %q, want HERDR_BIN_PATH", c.Bin)
	}
}

// S1.2 step 3: HC_TERMINAL_ID set -> hc, ahead of a herdr pane id.
func TestSelectStep3HCTerminalMeansHC(t *testing.T) {
	isolate(t)
	t.Setenv("HC_TERMINAL_ID", "t7")
	t.Setenv("HERDR_PANE_ID", "w1R:pA")
	t.Setenv("HERDR_SOCKET_PATH", "/tmp/herdr.sock")
	hc := herdrtest.NewHC(t).Use("BERMUDA_HC_BIN")
	sel := mustSelect(t)
	if sel.Name != "hc" || sel.Reason != "HC_TERMINAL_ID is set" {
		t.Fatalf("got %s", sel)
	}
	if b := sel.Backend.(*HC); b.Bin != hc.Bin() {
		t.Errorf("hc binary = %q, want BERMUDA_HC_BIN", b.Bin)
	}
	if n := len(hc.Calls()); n != 0 {
		t.Errorf("selecting by environment ran hc %d times, want none", n)
	}
}

// S1.2 step 4: a herdr pane id or socket path -> tui, without asking anyone.
func TestSelectStep4HerdrPaneOrSocketMeansTUI(t *testing.T) {
	for _, tc := range []struct{ env, reason string }{
		{"HERDR_PANE_ID", "HERDR_PANE_ID is set"},
		{"HERDR_SOCKET_PATH", "HERDR_SOCKET_PATH is set"},
	} {
		t.Run(tc.env, func(t *testing.T) {
			isolate(t)
			herdrFake := herdrtest.NewHerdr(t)
			hcFake := herdrtest.NewHC(t)
			onPath(t, herdrFake, hcFake)
			t.Setenv(tc.env, "x")
			sel := mustSelect(t)
			if sel.Name != "tui" || sel.Reason != tc.reason {
				t.Fatalf("got %s", sel)
			}
			if len(herdrFake.Calls())+len(hcFake.Calls()) != 0 {
				t.Error("a probe ran although the environment already decided")
			}
		})
	}
}

// S1.2 step 5: nothing in the environment, and herdr answers -> tui. hc is not
// asked.
func TestSelectStep5HerdrAnswersMeansTUI(t *testing.T) {
	isolate(t)
	herdrFake := herdrtest.NewHerdr(t)
	herdrFake.OnCLI("workspace list", herdrtest.Out(`{"id":"1","result":{"workspaces":[]}}`))
	hcFake := herdrtest.NewHC(t)
	onPath(t, herdrFake, hcFake)

	sel := mustSelect(t)
	if sel.Name != "tui" || sel.Reason != "herdr workspace list answered" {
		t.Fatalf("got %s", sel)
	}
	if got := herdrFake.CLI(""); len(got) != 1 || got[0].Line() != "workspace list" {
		t.Errorf("herdr was asked %v, want exactly workspace list", got)
	}
	if len(hcFake.Calls()) != 0 {
		t.Error("hc was probed although herdr answered")
	}
}

// S1.2 step 6: herdr does not answer, hc does -> hc.
func TestSelectStep6HCAnswersMeansHC(t *testing.T) {
	isolate(t)
	herdrFake := herdrtest.NewHerdr(t)
	herdrFake.OnCLI("workspace list", herdrtest.Fail(1, "no server"))
	hcFake := herdrtest.NewHC(t)
	hcFake.OnCLI("server status", herdrtest.Out(`{"live":1}`))
	onPath(t, herdrFake, hcFake)

	sel := mustSelect(t)
	if sel.Name != "hc" || sel.Reason != "hc server status answered" {
		t.Fatalf("got %s", sel)
	}
	if got := hcFake.CLI(""); len(got) != 1 || got[0].Line() != "server status" {
		t.Errorf("hc was asked %v, want exactly server status", got)
	}
}

func TestSelectStep6UsesBermudaHCBin(t *testing.T) {
	isolate(t)
	hcFake := herdrtest.NewHC(t).Use("BERMUDA_HC_BIN") // not on PATH
	hcFake.OnCLI("server status", herdrtest.Out("{}"))
	sel := mustSelect(t)
	if sel.Name != "hc" {
		t.Fatalf("got %s, want hc via BERMUDA_HC_BIN", sel)
	}
}

// A probe that hangs is abandoned after ProbeTimeout, and the next step runs.
func TestSelectProbeDeadlineThenNextStep(t *testing.T) {
	isolate(t)
	herdrFake := herdrtest.NewHerdr(t)
	herdrFake.OnCLI("workspace list", herdrtest.Hang())
	hcFake := herdrtest.NewHC(t)
	hcFake.OnCLI("server status", herdrtest.Out("{}"))
	onPath(t, herdrFake, hcFake)

	start := time.Now()
	sel := mustSelect(t)
	if sel.Name != "hc" {
		t.Fatalf("got %s, want hc after the herdr probe timed out", sel)
	}
	if took := time.Since(start); took < ProbeTimeout || took > 5*time.Second {
		t.Errorf("selection took %s, want about the %s probe deadline", took, ProbeTimeout)
	}
}

// S1.2 step 7: nobody answers.
func TestSelectStep7NobodyAnswers(t *testing.T) {
	t.Run("neither installed", func(t *testing.T) {
		isolate(t)
		_, err := Select()
		if !errors.Is(err, ErrNoHerdr) {
			t.Fatalf("err = %v, want ErrNoHerdr", err)
		}
		want := "no herdr found: neither the herdr TUI server nor herdr-core answered"
		if err.Error() != want {
			t.Errorf("message = %q, want %q", err, want)
		}
	})
	t.Run("both fail", func(t *testing.T) {
		isolate(t)
		herdrFake := herdrtest.NewHerdr(t)
		herdrFake.OnCLI("workspace list", herdrtest.Fail(1, "down"))
		hcFake := herdrtest.NewHC(t)
		hcFake.OnCLI("server status", herdrtest.Fail(3, "down"))
		onPath(t, herdrFake, hcFake)
		if _, err := Select(); !errors.Is(err, ErrNoHerdr) {
			t.Fatalf("err = %v, want ErrNoHerdr", err)
		}
	})
	t.Run("both hang", func(t *testing.T) {
		isolate(t)
		herdrFake := herdrtest.NewHerdr(t)
		herdrFake.OnCLI("workspace list", herdrtest.Hang())
		hcFake := herdrtest.NewHC(t)
		hcFake.OnCLI("server status", herdrtest.Hang())
		onPath(t, herdrFake, hcFake)
		start := time.Now()
		if _, err := Select(); !errors.Is(err, ErrNoHerdr) {
			t.Fatalf("err = %v, want ErrNoHerdr", err)
		}
		if took := time.Since(start); took > 6*time.Second {
			t.Errorf("two hung probes took %s", took)
		}
	})
}

// An empty variable is an unset one for every rule, so a test or a wrapper can
// clear it with =.
func TestSelectEmptyVariablesAreUnset(t *testing.T) {
	isolate(t)
	for _, k := range []string{"HERDR_BIN_PATH", "HC_TERMINAL_ID", "HERDR_PANE_ID", "HERDR_SOCKET_PATH"} {
		t.Setenv(k, "")
	}
	if _, err := Select(); !errors.Is(err, ErrNoHerdr) {
		t.Fatalf("err = %v, want every empty variable to fall through to ErrNoHerdr", err)
	}
}

func TestSelectionStringIsTheCommandLine(t *testing.T) {
	isolate(t)
	t.Setenv("HERDR_BIN_PATH", "/x/herdr")
	if got := mustSelect(t).String(); got != "tui (HERDR_BIN_PATH is set)" {
		t.Errorf("String() = %q", got)
	}
}
