package herdrtest

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

func run(t *testing.T, f *Fake, stdin string, args ...string) (out, errOut string, exit int) {
	t.Helper()
	cmd := exec.Command(f.Bin(), args...)
	cmd.Stdin = strings.NewReader(stdin)
	var o, e strings.Builder
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	if x, ok := err.(*exec.ExitError); ok {
		exit = x.ExitCode()
	} else if err != nil {
		t.Fatalf("run: %v", err)
	}
	return o.String(), e.String(), exit
}

func TestCLIRulesMatchByPrefixAndNewestWins(t *testing.T) {
	f := NewHC(t)
	f.OnCLI("send", Out("generic"))
	f.OnCLI("send t7", Out("specific"))
	if out, _, _ := run(t, f, "", "send", "t7", "hi"); out != "specific" {
		t.Errorf("send t7 -> %q, want the newer, narrower rule", out)
	}
	if out, _, _ := run(t, f, "", "send", "t8", "hi"); out != "generic" {
		t.Errorf("send t8 -> %q", out)
	}
}

func TestRepliesAdvanceAndTheLastRepeats(t *testing.T) {
	f := NewHC(t)
	f.OnCLI("wait", Out("one"), Out("two"))
	var got []string
	for i := 0; i < 4; i++ {
		out, _, _ := run(t, f, "", "wait", "t1")
		got = append(got, out)
	}
	if strings.Join(got, ",") != "one,two,two,two" {
		t.Errorf("replies = %v", got)
	}
}

func TestCLIErrorShapeAndExit(t *testing.T) {
	f := NewHC(t)
	f.OnCLI("kill", CLIError("not_found", "no terminal"))
	f.OnCLI("rm", Fail(2, "plain text"))
	f.OnCLI("get", OutExit(`{"error":{"kind":"x"}}`, 3))
	_, e, code := run(t, f, "", "kill", "t9")
	if code != 3 || !strings.Contains(e, `"kind":"not_found"`) || !strings.Contains(e, `"message":"no terminal"`) {
		t.Errorf("kill: exit %d stderr %q", code, e)
	}
	if _, e, code := run(t, f, "", "rm", "t9"); code != 2 || e != "plain text\n" {
		t.Errorf("rm: exit %d stderr %q", code, e)
	}
	if o, _, code := run(t, f, "", "get", "t9"); code != 3 || o != `{"error":{"kind":"x"}}` {
		t.Errorf("get: exit %d stdout %q", code, o)
	}
}

func TestContainsNarrowsARule(t *testing.T) {
	f := NewHC(t)
	f.OnCLI("run", Out("agent")).Contains("--bg")
	if out, _, _ := run(t, f, "", "run", "--bg", "claude"); out != "agent" {
		t.Errorf("with --bg: %q", out)
	}
	if _, e, code := run(t, f, "", "run", "claude"); code != 1 || !strings.Contains(e, "no rule") {
		t.Errorf("without --bg: exit %d stderr %q, want a loud failure", code, e)
	}
}

func TestUnmatchedCLICallFailsLoudlyAndIsStillRecorded(t *testing.T) {
	f := NewHC(t)
	_, e, code := run(t, f, "", "mystery", "arg")
	if code != 1 || e != "fake: no rule for: mystery arg\n" {
		t.Errorf("exit %d stderr %q", code, e)
	}
	if c := f.CLI("mystery"); len(c) != 1 {
		t.Errorf("calls = %v", c)
	}
}

// Arguments with spaces, quotes and newlines are recorded exactly.
func TestArgvIsRecordedExactly(t *testing.T) {
	f := NewHC(t)
	f.OnCLI("send", Out(""))
	text := "line one\n\"quoted\" it's  two  spaces"
	run(t, f, "", "send", "t7", text)
	c := f.CLI("send")
	if len(c) != 1 || len(c[0].Args) != 3 || c[0].Args[2] != text {
		t.Fatalf("recorded %v", c)
	}
}

func TestRPCRulesAnswerEachRequestAndRecordParams(t *testing.T) {
	f := NewHC(t)
	f.OnRPC("terminal.get", Result(`{"address":"t7"}`)).Contains(`"t7"`)
	f.OnRPC("terminal.get", RPCError("not_found", "no terminal")).Contains(`"t9"`)
	in := `{"jsonrpc":"2.0","id":1,"method":"terminal.get","params":{"terminal":"t7"}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"terminal.get","params":{"terminal":"t9"}}` + "\n" +
		`{"jsonrpc":"2.0","id":3,"method":"nosuch","params":{}}` + "\n"
	out, _, code := run(t, f, in, "connect")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 3 {
		t.Fatalf("exit %d, %d lines: %q", code, len(lines), out)
	}
	if lines[0] != `{"jsonrpc":"2.0","id":1,"result":{"address":"t7"}}` {
		t.Errorf("line 1 = %s", lines[0])
	}
	if !strings.Contains(lines[1], `"id":2`) || !strings.Contains(lines[1], `"kind":"not_found"`) {
		t.Errorf("line 2 = %s", lines[1])
	}
	if !strings.Contains(lines[2], `"id":3`) || !strings.Contains(lines[2], "unknown_method") {
		t.Errorf("line 3 = %s", lines[2])
	}
	rpcs := f.RPC("terminal.get")
	if len(rpcs) != 2 {
		t.Fatalf("recorded %d requests", len(rpcs))
	}
	var term string
	if err := rpcs[1].Param("terminal", &term); err != nil || term != "t9" {
		t.Errorf("params = %s (%v)", rpcs[1].Params, err)
	}
	if len(f.Processes()) != 1 || len(f.Calls()) != 3 {
		t.Errorf("processes %d, calls %d, want 1 and 3", len(f.Processes()), len(f.Calls()))
	}
}

func TestResultIsCompactedOntoOneLine(t *testing.T) {
	f := NewHC(t)
	f.OnRPC("doc.get", Result("{\n  \"value\": null,\n  \"version\": 0\n}"))
	out, _, _ := run(t, f, `{"jsonrpc":"2.0","id":1,"method":"doc.get","params":{}}`+"\n", "connect")
	if strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Errorf("response spans lines: %q", out)
	}
}

func TestDelayAndHang(t *testing.T) {
	f := NewHC(t)
	f.OnCLI("slow", Out("done").After(200*time.Millisecond))
	start := time.Now()
	out, _, _ := run(t, f, "", "slow")
	if out != "done" || time.Since(start) < 200*time.Millisecond {
		t.Errorf("out %q after %s, want the delay honoured", out, time.Since(start))
	}

	f.OnCLI("stuck", Hang())
	cmd := exec.Command(f.Bin(), "stuck")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	if cmd.ProcessState != nil {
		t.Fatal("a hung call returned")
	}
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
}

func TestReadStdinRecordsForACLIRule(t *testing.T) {
	f := NewHC(t)
	f.OnCLI("put", Out("")).ReadStdin()
	run(t, f, "payload\n", "put", "t1", "-")
	if c := f.CLI("put"); len(c) != 1 || c[0].Stdin != "payload\n" {
		t.Errorf("recorded %v", c)
	}
}

func TestUseSetsTheEnvironmentVariable(t *testing.T) {
	f := NewHerdrApp(t).Use("BERMUDA_HERDR_APP_BIN")
	if got := envOf("BERMUDA_HERDR_APP_BIN"); got != f.Bin() || !strings.HasSuffix(f.Bin(), "/herdr-app") {
		t.Errorf("BERMUDA_HERDR_APP_BIN = %q, stub %q", got, f.Bin())
	}
}
