package herdr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

// EnvBackend pins the backend: "tui" or "hc".
const EnvBackend = "BERMUDA_HERDR"

// ProbeTimeout is how long each probe in Select (steps 5 and 6) gets. A var so
// a test can shrink it.
var ProbeTimeout = DefaultProbeTimeout

// DefaultProbeTimeout is the 2 s of S1.2 steps 5 and 6.
const DefaultProbeTimeout = 2 * time.Second

// ErrNoHerdr is Select's answer when nothing answered (S1.2 step 7).
var ErrNoHerdr = errors.New("no herdr found: neither the herdr TUI server nor herdr-core answered")

// Selection is which backend this process talks to, and why.
type Selection struct {
	// Name is "tui" or "hc".
	Name string
	// Reason says which rule of S1.2 decided, in words a person can check:
	// "HC_TERMINAL_ID is set".
	Reason string
	// Backend is the client for it.
	Backend Backend
}

// String is the line "bermuda herdr backend" prints: "<tui|hc> (<reason>)".
func (s Selection) String() string { return fmt.Sprintf("%s (%s)", s.Name, s.Reason) }

// getenv reads a variable, counting an empty or blank one as unset: a test or a
// wrapper clears a variable by setting it to nothing, and that has to mean what
// unset means.
func getenv(key string) string { return strings.TrimSpace(os.Getenv(key)) }

// Select picks the backend, first rule that applies wins (S1.2):
//
//  1. BERMUDA_HERDR=tui|hc. Nothing else is accepted; empty counts as unset.
//  2. HERDR_BIN_PATH set: tui. Every existing test pins it, so no test reaches
//     a real core.
//  3. HC_TERMINAL_ID set: hc.
//  4. HERDR_PANE_ID or HERDR_SOCKET_PATH set: tui.
//  5. "herdr workspace list" answers within 2 s: tui.
//  6. "hc server status" answers within 2 s: hc.
//  7. Otherwise an error (ErrNoHerdr).
func Select() (Selection, error) {
	return SelectContext(context.Background())
}

// SelectContext is Select under a caller's context, which bounds the probes.
func SelectContext(ctx context.Context) (Selection, error) {
	if sel, ok, err := SelectEnv(); ok || err != nil {
		return sel, err
	}
	if probe(ctx, herdrcli.New().Bin, "workspace", "list") {
		return newSelection(NameTUI, "herdr workspace list answered"), nil
	}
	if probe(ctx, NewHC().Bin, "server", "status") {
		return newSelection(NameHC, "hc server status answered"), nil
	}
	return Selection{}, ErrNoHerdr
}

// SelectEnv is the half of Select that only reads the environment, steps 1 to 4.
// ok is false when none of them decides. It runs nothing, which matters to a
// caller that must not start anything: hc starts its core to answer a probe.
func SelectEnv() (sel Selection, ok bool, err error) {
	// Exactly "tui" or "hc", read as written: "HC", "Tui" and " hc" are errors, not
	// near misses. Only the empty string counts as unset.
	if v := os.Getenv(EnvBackend); v != "" {
		switch v {
		case NameTUI:
			return newSelection(NameTUI, EnvBackend+"=tui"), true, nil
		case NameHC:
			return newSelection(NameHC, EnvBackend+"=hc"), true, nil
		default:
			return Selection{}, false, fmt.Errorf("%s=%q is not a backend: allowed values are %q and %q",
				EnvBackend, v, NameTUI, NameHC)
		}
	}
	if getenv("HERDR_BIN_PATH") != "" {
		return newSelection(NameTUI, "HERDR_BIN_PATH is set"), true, nil
	}
	if getenv("HC_TERMINAL_ID") != "" {
		return newSelection(NameHC, "HC_TERMINAL_ID is set"), true, nil
	}
	if getenv("HERDR_PANE_ID") != "" {
		return newSelection(NameTUI, "HERDR_PANE_ID is set"), true, nil
	}
	if getenv("HERDR_SOCKET_PATH") != "" {
		return newSelection(NameTUI, "HERDR_SOCKET_PATH is set"), true, nil
	}
	return Selection{}, false, nil
}

// newSelection builds the backend for a chosen name. The TUI backend is the
// herdr client, bound to HERDR_BIN_PATH or herdr on PATH; the hc backend reads
// BERMUDA_HC_BIN and BERMUDA_HERDR_APP_BIN.
func newSelection(name, reason string) Selection {
	if name == NameHC {
		return Selection{Name: name, Reason: reason, Backend: NewHC()}
	}
	return Selection{Name: name, Reason: reason, Backend: herdrcli.New()}
}

// probe reports whether a command exits 0 within ProbeTimeout.
func probe(ctx context.Context, bin string, args ...string) bool {
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = killWaitDelay
	return cmd.Run() == nil
}
