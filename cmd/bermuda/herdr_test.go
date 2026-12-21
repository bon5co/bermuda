package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr"
	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
)

// hrdIsolate clears every variable herdr.Select reads and puts an empty
// directory first on PATH, so the tests never see the herdr and hc of the
// machine they run on (a herdr pane sets several of these).
func hrdIsolate(t *testing.T) {
	t.Helper()
	for _, k := range []string{herdr.EnvBackend, "HERDR_BIN_PATH", "HC_TERMINAL_ID", "HERDR_PANE_ID",
		"HERDR_SOCKET_PATH", herdr.EnvHCBin, herdr.EnvHerdrAppBin} {
		t.Setenv(k, "")
	}
	t.Setenv("PATH", t.TempDir()+":/usr/bin:/bin")
	old := herdr.ProbeTimeout
	herdr.ProbeTimeout = 400 * time.Millisecond
	t.Cleanup(func() { herdr.ProbeTimeout = old })
	herdr.ResetShared()
	t.Cleanup(herdr.ResetShared)
}

func hrdReport(t *testing.T, argv ...string) (stdout, stderr string, code int, err error) {
	t.Helper()
	var o, e bytes.Buffer
	code, err = hrdBackendReport(argv, &o, &e)
	return o.String(), e.String(), code, err
}

func TestHerdrBackendPrintsNameAndReason(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"explicit hc", map[string]string{"BERMUDA_HERDR": "hc"}, "hc (BERMUDA_HERDR=hc)\n"},
		{"explicit tui", map[string]string{"BERMUDA_HERDR": "tui"}, "tui (BERMUDA_HERDR=tui)\n"},
		{"inside herdr-core", map[string]string{"HC_TERMINAL_ID": "t3"}, "hc (HC_TERMINAL_ID is set)\n"},
		{"inside the TUI", map[string]string{"HERDR_PANE_ID": "w1-1"}, "tui (HERDR_PANE_ID is set)\n"},
		{"tests pin the TUI", map[string]string{"HERDR_BIN_PATH": "/x/herdr", "HC_TERMINAL_ID": "t3"}, "tui (HERDR_BIN_PATH is set)\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hrdIsolate(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			out, errOut, code, err := hrdReport(t)
			if err != nil || code != 0 || out != tc.want || errOut != "" {
				t.Fatalf("code %d, err %v, stdout %q, stderr %q, want stdout %q", code, err, out, errOut, tc.want)
			}
		})
	}
}

func TestHerdrBackendJSON(t *testing.T) {
	hrdIsolate(t)
	t.Setenv("BERMUDA_HERDR", "hc")
	out, _, code, err := hrdReport(t, "--json")
	if err != nil || code != 0 {
		t.Fatalf("code %d, err %v", code, err)
	}
	var got map[string]string
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout %q is not JSON: %v", out, err)
	}
	if len(got) != 2 || got["backend"] != "hc" || got["reason"] != "BERMUDA_HERDR=hc" {
		t.Errorf("got %v, want exactly backend and reason", got)
	}
	if strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Errorf("stdout %q is more than one line", out)
	}
}

// The probe steps: a herdr that answers means tui, and failing that an hc that
// answers means hc.
func TestHerdrBackendProbes(t *testing.T) {
	t.Run("herdr answers", func(t *testing.T) {
		hrdIsolate(t)
		h := herdrtest.NewHerdr(t)
		h.OnCLI("workspace list", herdrtest.Out("{}"))
		t.Setenv("PATH", h.Dir()+":"+os.Getenv("PATH"))
		out, _, code, err := hrdReport(t)
		if err != nil || code != 0 || out != "tui (herdr workspace list answered)\n" {
			t.Fatalf("code %d, err %v, stdout %q", code, err, out)
		}
	})
	t.Run("only hc answers", func(t *testing.T) {
		hrdIsolate(t)
		h := herdrtest.NewHerdr(t)
		h.OnCLI("workspace list", herdrtest.Fail(1, "no server"))
		c := herdrtest.NewHC(t)
		c.OnCLI("server status", herdrtest.Out("{}"))
		t.Setenv("PATH", h.Dir()+":"+c.Dir()+":"+os.Getenv("PATH"))
		out, _, code, err := hrdReport(t, "--json")
		if err != nil || code != 0 || !strings.Contains(out, `"backend":"hc"`) || !strings.Contains(out, "hc server status answered") {
			t.Fatalf("code %d, err %v, stdout %q", code, err, out)
		}
	})
}

// S1.3: when nothing answers the error goes to stderr unprefixed and the exit
// status is 1; stdout stays empty.
func TestHerdrBackendNothingAnswers(t *testing.T) {
	hrdIsolate(t)
	out, errOut, code, err := hrdReport(t)
	if err != nil || code != 1 || out != "" {
		t.Fatalf("code %d, err %v, stdout %q", code, err, out)
	}
	if errOut != "no herdr found: neither the herdr TUI server nor herdr-core answered\n" {
		t.Errorf("stderr = %q", errOut)
	}
}

func TestHerdrBackendInvalidSelector(t *testing.T) {
	for _, v := range []string{"HC", "Tui", " hc", "both", "1"} {
		t.Run(v, func(t *testing.T) {
			hrdIsolate(t)
			t.Setenv("BERMUDA_HERDR", v)
			out, errOut, code, err := hrdReport(t)
			if err != nil || code != 1 || out != "" {
				t.Fatalf("code %d, err %v, stdout %q", code, err, out)
			}
			if !strings.Contains(errOut, "BERMUDA_HERDR") || !strings.Contains(errOut, `"tui"`) || !strings.Contains(errOut, `"hc"`) {
				t.Errorf("stderr %q does not name the variable and the allowed values", errOut)
			}
		})
	}
}

func TestHerdrBackendBadFlag(t *testing.T) {
	hrdIsolate(t)
	_, _, code, err := hrdReport(t, "--nope")
	if err == nil || code == 0 {
		t.Fatalf("code %d, err %v, want a flag error", code, err)
	}
}

func TestHerdrCmdDispatch(t *testing.T) {
	if err := herdrCmd(nil); err == nil || !strings.Contains(err.Error(), "usage: bermuda herdr backend") {
		t.Errorf("no args: %v", err)
	}
	if err := herdrCmd([]string{"nosuch"}); err == nil || !strings.Contains(err.Error(), "nosuch") {
		t.Errorf("unknown subcommand: %v", err)
	}
	hrdIsolate(t)
	t.Setenv("BERMUDA_HERDR", "tui")
	if _, ok := commands()["herdr"]; !ok {
		t.Error("herdr is not registered in commands()")
	}
	// Through the real entry point, the line goes to stdout.
	out, err := captureStdout(t, func() error { return herdrCmd([]string{"backend"}) })
	if err != nil || out != "tui (BERMUDA_HERDR=tui)\n" {
		t.Errorf("out %q, err %v", out, err)
	}
}

// End to end through the built binary, for what a unit call cannot see: the
// process exit status, and that main does not prefix the error.
func TestHerdrBackendBinaryExitStatus(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	bin := filepath.Join(t.TempDir(), "bermuda")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	run := func(env []string, args ...string) (string, string, int) {
		cmd := exec.Command(bin, append([]string{"herdr", "backend"}, args...)...)
		cmd.Env = append([]string{"PATH=" + t.TempDir() + ":/usr/bin:/bin", "BERMUDA_STATE_DIR=" + t.TempDir(), "HOME=" + t.TempDir()}, env...)
		var o, e bytes.Buffer
		cmd.Stdout, cmd.Stderr = &o, &e
		code := 0
		if err := cmd.Run(); err != nil {
			x, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatalf("run: %v", err)
			}
			code = x.ExitCode()
		}
		return o.String(), e.String(), code
	}
	if out, e, code := run([]string{"BERMUDA_HERDR=hc"}); code != 0 || out != "hc (BERMUDA_HERDR=hc)\n" || e != "" {
		t.Errorf("hc: exit %d stdout %q stderr %q", code, out, e)
	}
	out, e, code := run(nil)
	if code != 1 || out != "" || e != "no herdr found: neither the herdr TUI server nor herdr-core answered\n" {
		t.Errorf("nothing answers: exit %d stdout %q stderr %q", code, out, e)
	}
	if _, e, code := run([]string{"BERMUDA_HERDR=HC"}); code != 1 || !strings.Contains(e, "allowed values") {
		t.Errorf("invalid: exit %d stderr %q", code, e)
	}
}
