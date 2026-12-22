package herdr

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

func TestNewHCReadsTheBinaryOverrides(t *testing.T) {
	t.Setenv(EnvHCBin, "/opt/hc")
	t.Setenv(EnvHerdrAppBin, "/opt/herdr-app")
	if h := NewHC(); h.Bin != "/opt/hc" || h.AppBin != "/opt/herdr-app" {
		t.Fatalf("NewHC() = %q, %q", h.Bin, h.AppBin)
	}
	t.Setenv(EnvHCBin, "")
	t.Setenv(EnvHerdrAppBin, "  ")
	if h := NewHC(); h.Bin != "hc" || h.AppBin != "herdr-app" {
		t.Fatalf("with the variables empty NewHC() = %q, %q, want hc and herdr-app on PATH", h.Bin, h.AppBin)
	}
}

// S1.7: the error carries the command, the exit code and the error JSON's kind
// and message.
func TestCallErrorCarriesCommandExitKindAndMessage(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnCLI("kill", herdrtest.CLIError("not_found", `no terminal "t9"`))

	_, err := h.hc(context.Background(), "kill", "t9")

	var ce *CallError
	if !errors.As(err, &ce) {
		t.Fatalf("err = %v (%T), want a *CallError", err, err)
	}
	if ce.ExitCode != 3 || ce.Kind != "not_found" || ce.Message != `no terminal "t9"` {
		t.Errorf("CallError = %+v", ce)
	}
	if len(ce.Args) != 2 || ce.Args[0] != "kill" || ce.Args[1] != "t9" {
		t.Errorf("Args = %v", ce.Args)
	}
	for _, want := range []string{"hc kill t9", "exit 3", "not_found", `no terminal "t9"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
	if !IsNotFound(err) || !IsKind(err, "not_found") || IsKind(err, "unavailable") || ErrorKind(err) != "not_found" {
		t.Error("kind helpers disagree with the error")
	}
}

// hc prints its error JSON on stderr; a program that prints it on stdout is
// read the same way.
func TestCallErrorJSONOnStdoutIsReadToo(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnCLI("rm", herdrtest.OutExit(`{"error":{"kind":"live","message":"still running"}}`, 3))
	_, err := h.hc(context.Background(), "rm", "t1")
	if !IsKind(err, "live") || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("err = %v", err)
	}
}

func TestErrorJSONReadsBothShapes(t *testing.T) {
	tests := []struct {
		name, in, kind, msg string
		ok                  bool
	}{
		{"cli", `{"error":{"hint":"h","kind":"unavailable","message":"t7 is still starting"}}`, "unavailable", "t7 is still starting", true},
		{"rpc", `{"error":{"code":-32000,"data":{"hint":"h","kind":"conflict"},"message":"at version 1"},"id":6}`, "conflict", "at version 1", true},
		{"rpc without kind", `{"error":{"code":-32700,"message":"parse"}}`, "", "parse", true},
		{"success", `{"result":{}}`, "", "", false},
		{"not json", "boom", "", "", false},
		{"empty", "", "", "", false},
	}
	for _, tc := range tests {
		kind, msg, ok := errorJSON([]byte(tc.in))
		if kind != tc.kind || msg != tc.msg || ok != tc.ok {
			t.Errorf("%s: errorJSON = %q, %q, %v; want %q, %q, %v", tc.name, kind, msg, ok, tc.kind, tc.msg, tc.ok)
		}
	}
}

func TestCallErrorWithoutJSONKeepsStderrText(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnCLI("read", herdrtest.Fail(2, "hc: server not running"))
	_, err := h.hc(context.Background(), "read", "t1")
	var ce *CallError
	if !errors.As(err, &ce) || ce.Kind != "" || ce.ExitCode != 2 || ce.Message != "hc: server not running" {
		t.Fatalf("err = %v, ce = %+v", err, ce)
	}
}

func TestCallErrorWhenTheProgramCannotStart(t *testing.T) {
	h := &HC{Bin: "/nonexistent/hc"}
	_, err := h.hc(context.Background(), "ls")
	var ce *CallError
	if !errors.As(err, &ce) || ce.Kind != "exec" || ce.ExitCode != -1 {
		t.Fatalf("err = %v, ce = %+v", err, ce)
	}
}

// Long arguments (a whole prompt) are cut in the message, not in Args.
func TestCallErrorMessageCutsLongArguments(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnCLI("send", herdrtest.CLIError("blocked", "dialog open"))
	long := strings.Repeat("x", 300)
	_, err := h.hc(context.Background(), "send", "t1", long)
	if len(err.Error()) > 200 {
		t.Errorf("error is %d bytes: %q", len(err.Error()), err)
	}
	var ce *CallError
	errors.As(err, &ce)
	if ce.Args[2] != long {
		t.Error("Args lost the full argument")
	}
}

// S1.7: every call has its own deadline.
func TestEveryCallHasItsOwnDeadline(t *testing.T) {
	h, fake := fastHC(t)
	h.CallTimeout = 150 * time.Millisecond
	fake.OnCLI("ls", herdrtest.Hang())

	start := time.Now()
	_, err := h.hc(context.Background(), "ls")
	took := time.Since(start)

	var ce *CallError
	if !errors.As(err, &ce) || ce.Kind != "timeout" || ce.ExitCode != -1 {
		t.Fatalf("err = %v, ce = %+v", err, ce)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Error("the timeout does not unwrap to context.DeadlineExceeded")
	}
	if !strings.Contains(err.Error(), "150ms") || !strings.Contains(err.Error(), "hc ls") {
		t.Errorf("message %q does not say what timed out and after how long", err)
	}
	if took > 2*time.Second {
		t.Errorf("a hung call held the caller for %s", took)
	}
}

func TestDefaultCallDeadlineIsTenSeconds(t *testing.T) {
	if got := (&HC{}).callTimeout(); got != 10*time.Second {
		t.Fatalf("default call timeout = %s, want 10s", got)
	}
	if got := (&HC{CallTimeout: time.Second}).callTimeout(); got != time.Second {
		t.Fatalf("explicit call timeout = %s", got)
	}
}

// hc wait is the exception: it has no deadline of its own, only the caller's.
func TestWaitIsExemptFromTheCallDeadline(t *testing.T) {
	h, fake := fastHC(t)
	h.CallTimeout = 100 * time.Millisecond
	fake.OnCLI("wait", herdrtest.Out(`{"status":"idle"}`).After(400*time.Millisecond))

	if _, err := h.hcWait(context.Background(), "wait", "t1"); err != nil {
		t.Fatalf("hcWait: %v, want it to outlast the call deadline", err)
	}
	fake.OnCLI("ls", herdrtest.Out("{}").After(400*time.Millisecond))
	if _, err := h.hc(context.Background(), "ls"); !IsKind(err, "timeout") {
		t.Fatalf("an ordinary call of the same length: %v, want a timeout", err)
	}
}

func TestWaitStillObeysTheCallersContext(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnCLI("wait", herdrtest.Hang())
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err := h.hcWait(ctx, "wait", "t1")
	if !IsKind(err, "timeout") || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the caller's deadline reported as a timeout", err)
	}

	ctx2, cancel2 := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel2() }()
	_, err = h.hcWait(ctx2, "wait", "t1")
	if !IsKind(err, "cancelled") || !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want cancelled", err)
	}
}

// herdr-app calls get the same deadline and a "no window" kind.
func TestAppDoRunsTheCommandWithJSONParams(t *testing.T) {
	h, _ := fastHC(t)
	app := herdrtest.NewHerdrApp(t)
	h.AppBin = app.Bin()
	app.OnCLI("do terminal.keep", herdrtest.Out(`{"ok":true}`))

	out, err := h.AppDo(context.Background(), "terminal.keep", map[string]string{"terminal": "t7", "place": "tab"})
	if err != nil || !strings.Contains(string(out), "ok") {
		t.Fatalf("AppDo = %q, %v", out, err)
	}
	calls := app.CLI("do")
	if len(calls) != 1 || len(calls[0].Args) != 3 || calls[0].Args[1] != "terminal.keep" ||
		calls[0].Args[2] != `{"place":"tab","terminal":"t7"}` {
		t.Fatalf("herdr-app was called with %v", calls)
	}
}

func TestAppDoNoWindow(t *testing.T) {
	h, _ := fastHC(t)
	app := herdrtest.NewHerdrApp(t)
	h.AppBin = app.Bin()
	app.OnCLI("do", herdrtest.Fail(1, "herdr-app: no Herdr window at /tmp/herdr-app.sock"))
	_, err := h.AppDo(context.Background(), "tab.rename", map[string]string{"tab": "x"})
	if !IsNoWindow(err) {
		t.Fatalf("err = %v, want kind no_window", err)
	}
}

func TestAppDoHasADeadline(t *testing.T) {
	h, _ := fastHC(t)
	h.CallTimeout = 120 * time.Millisecond
	app := herdrtest.NewHerdrApp(t)
	h.AppBin = app.Bin()
	app.OnCLI("do", herdrtest.Hang())
	start := time.Now()
	_, err := h.AppDo(context.Background(), "tab.rename", map[string]string{})
	if !IsKind(err, "timeout") || time.Since(start) > 2*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
}
