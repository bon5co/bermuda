package herdr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Defaults for the hc backend. Each is a field on HC so a test can shrink it.
const (
	// DefaultCallTimeout is how long any one hc or herdr-app call gets (S1.7).
	// hc wait is the exception: waiting is its whole job, and its caller's
	// context is the only bound it takes.
	DefaultCallTimeout = 10 * time.Second
	// DefaultSendRetryEvery and DefaultSendRetryFor are the S2.7 rule: on
	// "unavailable", try again every second for up to 15 seconds...
	DefaultSendRetryEvery = 1 * time.Second
	DefaultSendRetryFor   = 15 * time.Second
	// DefaultSendTotal ...and never spend more than 20 seconds on one target,
	// attempts included.
	DefaultSendTotal = 20 * time.Second
	// FaDefaultSendDeadline is how long one attempt at a send of the runner's own
	// (a job prompt, /clear, a resend) gets, in place of DefaultCallTimeout (R20):
	// hc holds a send until the program's output has been quiet, and a person's
	// unfinished draft for up to a minute, and a send cut after the text went in
	// would lose sight of an agent that is at work on it.
	FaDefaultSendDeadline = 60 * time.Second
	// DefaultDocAttempts is how many times a read-modify-write of a core
	// document is tried against concurrent writers before giving up.
	DefaultDocAttempts = 8
	// killWaitDelay is how long a killed command gets to release its pipes
	// before Wait gives up on them. Without it a child that outlives its
	// parent shell holds the pipe open and the deadline never fires.
	killWaitDelay = 300 * time.Millisecond
)

// Environment variables naming the executables (S1.4), as HERDR_BIN_PATH does
// for herdr.
const (
	EnvHCBin       = "BERMUDA_HC_BIN"
	EnvHerdrAppBin = "BERMUDA_HERDR_APP_BIN"
)

// HC is the hc backend: herdr-core driven through hc (and herdr-app, for the
// few things only a window can do).
//
// Methods the three follow-on slices own are in hc_threads.go, hc_run.go and
// hc_spaces.go; everything they share is in the other hc*.go files.
type HC struct {
	// Bin is the hc executable; AppBin the herdr-app one.
	Bin    string
	AppBin string

	// CallTimeout bounds each call (S1.7). Zero means DefaultCallTimeout.
	CallTimeout time.Duration
	// SendRetryEvery, SendRetryFor and SendTotal are the S2.7 retry rule. Zero
	// means the Default constants.
	SendRetryEvery time.Duration
	SendRetryFor   time.Duration
	SendTotal      time.Duration
	// FaSendDeadline bounds one attempt at a send of the runner's own (R20). Zero
	// means FaDefaultSendDeadline.
	FaSendDeadline time.Duration
	// DocAttempts bounds a document read-modify-write. Zero means
	// DefaultDocAttempts.
	DocAttempts int
}

// NewHC returns an HC bound to BERMUDA_HC_BIN and BERMUDA_HERDR_APP_BIN, or to
// hc and herdr-app on PATH (S1.4). Empty counts as unset.
func NewHC() *HC {
	h := &HC{Bin: "hc", AppBin: "herdr-app"}
	if v := strings.TrimSpace(os.Getenv(EnvHCBin)); v != "" {
		h.Bin = v
	}
	if v := strings.TrimSpace(os.Getenv(EnvHerdrAppBin)); v != "" {
		h.AppBin = v
	}
	return h
}

// Name is "hc".
func (h *HC) Name() string { return NameHC }

func (h *HC) callTimeout() time.Duration { return orDefault(h.CallTimeout, DefaultCallTimeout) }
func (h *HC) sendRetryEvery() time.Duration {
	return orDefault(h.SendRetryEvery, DefaultSendRetryEvery)
}
func (h *HC) sendRetryFor() time.Duration { return orDefault(h.SendRetryFor, DefaultSendRetryFor) }
func (h *HC) sendTotal() time.Duration    { return orDefault(h.SendTotal, DefaultSendTotal) }
func (h *HC) faSendDeadline() time.Duration {
	return orDefault(h.FaSendDeadline, FaDefaultSendDeadline)
}
func (h *HC) docAttempts() int {
	if h.DocAttempts > 0 {
		return h.DocAttempts
	}
	return DefaultDocAttempts
}

func orDefault(v, def time.Duration) time.Duration {
	if v > 0 {
		return v
	}
	return def
}

// CallError is a failed hc or herdr-app call (S1.7). It carries the command,
// the exit code and the error JSON's kind and message, because "hc failed" is
// not something a person reading a park note can act on.
type CallError struct {
	// Cmd is the command with its arguments, long ones cut, for the message.
	Cmd string
	// Args are the arguments as they were passed.
	Args []string
	// ExitCode is the process's exit status, 0 for a JSON-RPC error carried by a
	// process that itself succeeded, and -1 when there was no status at all
	// (never started, or killed at the deadline).
	ExitCode int
	// Kind is the error JSON's kind ("not_found", "unavailable", "conflict"...),
	// or one of ours: "timeout" (a deadline passed), "cancelled" (the caller's
	// context was cancelled), "exec" (the program could not be started), "no_reply" (a
	// JSON-RPC request got no answer), "no_window" (herdr-app has no window).
	Kind string
	// Message is the error JSON's message, or the program's stderr when it
	// printed no JSON.
	Message string
	// Err is the underlying cause: context.DeadlineExceeded for a timeout, the
	// exec error for a start failure.
	Err error
}

func (e *CallError) Error() string {
	var b strings.Builder
	b.WriteString(e.Cmd)
	if e.ExitCode > 0 {
		fmt.Fprintf(&b, ": exit %d", e.ExitCode)
	}
	if e.Kind != "" {
		fmt.Fprintf(&b, ": %s", e.Kind)
	}
	if e.Message != "" {
		fmt.Fprintf(&b, ": %s", e.Message)
	}
	return b.String()
}

// Unwrap exposes the cause, so errors.Is(err, context.DeadlineExceeded) holds
// for a call that timed out.
func (e *CallError) Unwrap() error { return e.Err }

// ErrorKind is the Kind of the *CallError err wraps, or "" when it wraps none.
func ErrorKind(err error) string {
	var ce *CallError
	if errors.As(err, &ce) {
		return ce.Kind
	}
	return ""
}

// IsKind reports whether err is a *CallError of the given kind.
func IsKind(err error, kind string) bool { return err != nil && ErrorKind(err) == kind }

// IsNotFound reports whether hc said the terminal does not exist.
func IsNotFound(err error) bool { return IsKind(err, "not_found") }

// IsNoWindow reports whether herdr-app said no window is running.
func IsNoWindow(err error) bool { return IsKind(err, "no_window") }

// describeCmd renders a command for an error message: arguments cut to 48
// runes so a long prompt does not become the whole message.
func describeCmd(bin string, args []string) string {
	parts := []string{baseName(bin)}
	for _, a := range args {
		r := []rune(a)
		if len(r) > 48 {
			a = string(r[:48]) + "…"
		}
		parts = append(parts, a)
	}
	return strings.Join(parts, " ")
}

func baseName(p string) string {
	if i := strings.LastIndexAny(p, "/\\"); i >= 0 {
		return p[i+1:]
	}
	return p
}

// errorJSON reads the error out of what a command printed. It accepts both
// shapes hc produces: the CLI's {"error":{"kind","message","hint"}} and
// JSON-RPC's {"error":{"code","message","data":{"kind"}}}.
func errorJSON(raw []byte) (kind, message string, ok bool) {
	var env struct {
		Error *struct {
			Kind    string `json:"kind"`
			Message string `json:"message"`
			Data    *struct {
				Kind string `json:"kind"`
			} `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(raw), &env); err != nil || env.Error == nil {
		return "", "", false
	}
	kind = env.Error.Kind
	if kind == "" && env.Error.Data != nil {
		kind = env.Error.Data.Kind
	}
	return kind, env.Error.Message, true
}

// run executes one command and returns its stdout. deadline is this call's own
// bound; zero means only ctx bounds it (hc wait).
func run(ctx context.Context, bin string, stdin string, deadline time.Duration, args ...string) ([]byte, error) {
	return faRunEnv(ctx, nil, bin, stdin, deadline, args...)
}

// faSenderEnv is the variable hc knows the sender of a message by. When it names
// a terminal an agent runs in, hc types <hc from="...">text</hc> instead of the
// text.
const faSenderEnv = "HC_TERMINAL_ID"

// faAnonymousEnv is this process's environment without faSenderEnv, for a send
// that has to arrive exactly as it was written (R13).
func faAnonymousEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if !strings.HasPrefix(kv, faSenderEnv+"=") {
			out = append(out, kv)
		}
	}
	return out
}

// faRunEnv is run with an environment of the caller's choosing; nil is this
// process's own.
func faRunEnv(ctx context.Context, env []string, bin string, stdin string, deadline time.Duration, args ...string) ([]byte, error) {
	callCtx := ctx
	if deadline > 0 {
		var cancel context.CancelFunc
		callCtx, cancel = context.WithTimeout(ctx, deadline)
		defer cancel()
	}
	cmd := exec.CommandContext(callCtx, bin, args...)
	cmd.Env = env
	cmd.WaitDelay = killWaitDelay
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	runErr := cmd.Run()
	desc := describeCmd(bin, args)

	if runErr == nil {
		return stdout.Bytes(), nil
	}
	switch {
	case ctx.Err() != nil:
		// The caller's own context ended. A deadline it set is a timeout; anything
		// else is a cancel.
		kind := "cancelled"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			kind = "timeout"
		}
		return stdout.Bytes(), &CallError{Cmd: desc, Args: args, ExitCode: -1, Kind: kind,
			Message: ctx.Err().Error(), Err: ctx.Err()}
	case callCtx.Err() != nil:
		return stdout.Bytes(), &CallError{Cmd: desc, Args: args, ExitCode: -1, Kind: "timeout",
			Message: fmt.Sprintf("no answer within %s", deadline), Err: context.DeadlineExceeded}
	}
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) {
		return stdout.Bytes(), &CallError{Cmd: desc, Args: args, ExitCode: -1, Kind: "exec",
			Message: runErr.Error(), Err: runErr}
	}
	ce := &CallError{Cmd: desc, Args: args, ExitCode: exitErr.ExitCode(), Err: runErr}
	// hc writes its error JSON to stderr; herdr-app and older builds may use
	// stdout. Look in both before settling for the raw text.
	for _, raw := range [][]byte{stderr.Bytes(), stdout.Bytes()} {
		if kind, msg, ok := errorJSON(raw); ok {
			ce.Kind, ce.Message = kind, msg
			return stdout.Bytes(), ce
		}
	}
	ce.Message = strings.TrimSpace(stderr.String())
	if ce.Message == "" {
		ce.Message = strings.TrimSpace(stdout.String())
	}
	return stdout.Bytes(), ce
}

// hc runs an hc subcommand under the call deadline.
func (h *HC) hc(ctx context.Context, args ...string) ([]byte, error) {
	return run(ctx, h.Bin, "", h.callTimeout(), args...)
}

// hcWait runs an hc subcommand with no deadline of its own. Only hc wait uses
// it (S1.7): the caller's context bounds the wait.
func (h *HC) hcWait(ctx context.Context, args ...string) ([]byte, error) {
	return run(ctx, h.Bin, "", 0, args...)
}

// AppDo runs "herdr-app do <command> <json>" under the call deadline and
// returns what it printed. It fails with kind "no_window" when no herdr-app
// window is running, which is not an error a caller needs to report: visibility
// is best-effort.
func (h *HC) AppDo(ctx context.Context, command string, params any) ([]byte, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("herdr-app do %s: encode params: %w", command, err)
	}
	out, err := run(ctx, h.AppBin, "", h.callTimeout(), "do", command, string(raw))
	var ce *CallError
	if errors.As(err, &ce) && ce.Kind == "" && strings.Contains(ce.Message, "no Herdr window") {
		ce.Kind = "no_window"
	}
	return out, err
}
