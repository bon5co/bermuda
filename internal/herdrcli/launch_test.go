package herdrcli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// launchFake is a herdr stand-in that answers the three calls Launch composes,
// each differently, which the single-reply fakeHerdr cannot.
type launchFake struct {
	t    *testing.T
	dir  string
	args string
}

// newLaunchFake scripts: tab create answers with pane p9 in tab t9 (or fails
// with tabErr when it is set); process-info says the pane is at its shell
// prompt; agent start answers agent_pane_busy busyStarts times, then startErr
// when set, then succeeds.
func newLaunchFake(t *testing.T, busyStarts int, startErr, tabErr string) *launchFake {
	t.Helper()
	dir := t.TempDir()
	f := &launchFake{t: t, dir: dir, args: filepath.Join(dir, "args")}
	script := "#!/bin/sh\n" +
		"D='" + dir + "'\n" +
		"echo '###' >> \"$D/args\"\n" +
		"for a in \"$@\"; do printf '%s\\n' \"$a\" >> \"$D/args\"; done\n" +
		"case \"$1 $2\" in\n" +
		"\"tab create\")\n" +
		"  if [ -n '" + tabErr + "' ]; then echo '" + tabErr + "' >&2; exit 1; fi\n" +
		"  echo '{\"id\":\"1\",\"result\":{\"root_pane\":{\"pane_id\":\"p9\",\"tab_id\":\"t9\",\"workspace_id\":\"w1\"}}}' ;;\n" +
		"\"pane process-info\")\n" +
		"  echo '{\"id\":\"1\",\"result\":{\"process_info\":{\"pane_id\":\"p9\",\"shell_pid\":42,\"foreground_process_group_id\":42}}}' ;;\n" +
		"\"agent start\")\n" +
		"  n=$(cat \"$D/count\" 2>/dev/null || echo 0); n=$((n + 1)); echo $n > \"$D/count\"\n" +
		"  if [ $n -le " + strconv.Itoa(busyStarts) + " ]; then\n" +
		"    echo '{\"id\":\"1\",\"error\":{\"code\":\"agent_pane_busy\",\"message\":\"pane busy\"}}' >&2; exit 1; fi\n" +
		"  if [ -n '" + startErr + "' ]; then echo '" + startErr + "' >&2; exit 1; fi\n" +
		"  echo '{\"id\":\"1\",\"result\":{\"agent\":{\"name\":\"bm-x\",\"pane_id\":\"p9\"}}}' ;;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(dir, "herdr"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *launchFake) client() *Client { return &Client{Bin: filepath.Join(f.dir, "herdr")} }

// calls returns the argument lists of every invocation, in order.
func (f *launchFake) calls() [][]string {
	b, err := os.ReadFile(f.args)
	if err != nil {
		return nil
	}
	var out [][]string
	var cur []string
	for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		if line == "###" {
			if cur != nil {
				out = append(out, cur)
			}
			cur = []string{}
			continue
		}
		cur = append(cur, line)
	}
	if cur != nil {
		out = append(out, cur)
	}
	return out
}

func (f *launchFake) starts() int {
	n := 0
	for _, c := range f.calls() {
		if len(c) > 1 && c[0] == "agent" && c[1] == "start" {
			n++
		}
	}
	return n
}

func testSpec() LaunchSpec {
	return LaunchSpec{
		WorkspaceID: "w1", TabLabel: "nightly", CWD: "/work",
		Env:       map[string]string{"BERMUDA_RUN_DIR": "/runs/r1"},
		AgentName: "bm-x", Kind: "claude", AgentArgs: []string{"--model", "opus"},
		RunID: "r1", JobID: "nightly", Timeout: 5 * time.Second,
	}
}

func TestClientNameIsTUI(t *testing.T) {
	if got := New().Name(); got != "tui" {
		t.Fatalf("Name() = %q, want tui", got)
	}
}

// Launch is the three calls the runner used to make, with the arguments it used
// to pass: tab create, then process-info until the shell is up, then agent start.
func TestLaunchComposesTabCreateShellWaitAndAgentStart(t *testing.T) {
	f := newLaunchFake(t, 0, "", "")
	got, err := f.client().Launch(context.Background(), testSpec())
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if got == nil || got.PaneID != "p9" || got.TabID != "t9" {
		t.Fatalf("Launched = %+v, want pane p9 in tab t9", got)
	}
	calls := f.calls()
	if len(calls) != 3 {
		t.Fatalf("calls = %v, want tab create, process-info, agent start", calls)
	}
	tab := calls[0]
	if tab[0] != "tab" || tab[1] != "create" ||
		!hasFlagValue(tab, "--workspace", "w1") || !hasFlagValue(tab, "--label", "nightly") ||
		!hasFlagValue(tab, "--cwd", "/work") || !hasFlagValue(tab, "--env", "BERMUDA_RUN_DIR=/runs/r1") ||
		!hasArg(tab, "--no-focus") {
		t.Errorf("tab create args = %v", tab)
	}
	if c := calls[1]; c[0] != "pane" || c[1] != "process-info" || !hasFlagValue(c, "--pane", "p9") {
		t.Errorf("process-info args = %v", c)
	}
	start := calls[2]
	if start[0] != "agent" || start[1] != "start" || start[2] != "bm-x" ||
		!hasFlagValue(start, "--kind", "claude") || !hasFlagValue(start, "--pane", "p9") {
		t.Errorf("agent start args = %v", start)
	}
	if n := len(start); start[n-3] != "--" || start[n-2] != "--model" || start[n-1] != "opus" {
		t.Errorf("agent args did not follow --: %v", start)
	}
}

// A pane can look idle to process-info and still be refused as agent_pane_busy,
// so the start is retried rather than failed.
func TestLaunchRetriesAgentPaneBusy(t *testing.T) {
	f := newLaunchFake(t, 2, "", "")
	got, err := f.client().Launch(context.Background(), testSpec())
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if got == nil || got.TabID != "t9" {
		t.Fatalf("Launched = %+v", got)
	}
	if n := f.starts(); n != 3 {
		t.Fatalf("agent start called %d times, want 3 (two busy, one success)", n)
	}
}

// When the pane stays busy past the timeout the launch fails with the busy
// error underneath, "start agent:" in front, and the tab named for the caller
// to close.
func TestLaunchGivesUpWhenPaneStaysBusy(t *testing.T) {
	f := newLaunchFake(t, 1000, "", "")
	spec := testSpec()
	spec.Timeout = 700 * time.Millisecond
	got, err := f.client().Launch(context.Background(), spec)
	if err == nil {
		t.Fatal("Launch succeeded against a pane that never became ready")
	}
	if got == nil || got.TabID != "t9" || got.PaneID != "p9" {
		t.Fatalf("Launched = %+v, want the created tab so the caller can close it", got)
	}
	if !strings.HasPrefix(err.Error(), "start agent: agent did not start within 700ms: ") {
		t.Errorf("error = %q", err)
	}
	if !Code(err, "agent_pane_busy") {
		t.Errorf("error %v does not carry agent_pane_busy", err)
	}
}

func TestLaunchDoesNotRetryOtherStartErrors(t *testing.T) {
	f := newLaunchFake(t, 0, `{"id":"1","error":{"code":"agent_name_taken","message":"taken"}}`, "")
	got, err := f.client().Launch(context.Background(), testSpec())
	if err == nil || !Code(err, "agent_name_taken") {
		t.Fatalf("err = %v, want agent_name_taken", err)
	}
	if !strings.HasPrefix(err.Error(), "start agent: ") {
		t.Errorf("error = %q, want the start agent: prefix", err)
	}
	if got == nil || got.TabID != "t9" {
		t.Errorf("Launched = %+v, want the tab", got)
	}
	if n := f.starts(); n != 1 {
		t.Errorf("agent start called %d times, want 1", n)
	}
}

// No tab, no Launched: there is nothing for the caller to close.
func TestLaunchTabCreateFailureReturnsNoLaunched(t *testing.T) {
	f := newLaunchFake(t, 0, "", `{"id":"1","error":{"code":"workspace_not_found","message":"gone"}}`)
	got, err := f.client().Launch(context.Background(), testSpec())
	if got != nil {
		t.Fatalf("Launched = %+v, want nil when no tab was created", got)
	}
	if err == nil || !strings.HasPrefix(err.Error(), "create tab: ") {
		t.Fatalf("err = %v, want the create tab: prefix", err)
	}
	var he *Error
	if !errors.As(err, &he) || he.Code != "workspace_not_found" {
		t.Errorf("err = %v, want the herdr error underneath", err)
	}
	if n := len(f.calls()); n != 1 {
		t.Errorf("calls after a failed tab create = %d, want 1", n)
	}
}
