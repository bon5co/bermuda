package herdr

import (
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v4/internal/herdrcli"
)

func herdrcliNew() *herdrcli.Client { return herdrcli.New() }

// isolate clears every variable Select reads and points PATH at an empty
// directory plus the system's, so a test never sees the herdr or hc of the
// machine it runs on (this one has both, and a live herdr pane).
func isolate(t *testing.T) {
	t.Helper()
	for _, k := range []string{EnvBackend, "HERDR_BIN_PATH", "HC_TERMINAL_ID", "HERDR_PANE_ID",
		"HERDR_SOCKET_PATH", EnvHCBin, EnvHerdrAppBin} {
		t.Setenv(k, "")
	}
	t.Setenv("PATH", t.TempDir()+":/usr/bin:/bin")
	old := ProbeTimeout
	ProbeTimeout = 400 * time.Millisecond
	t.Cleanup(func() { ProbeTimeout = old })
	ResetShared()
	t.Cleanup(ResetShared)
}

// onPath puts fakes' directories first on PATH.
func onPath(t *testing.T, fakes ...*herdrtest.Fake) {
	t.Helper()
	var dirs []string
	for _, f := range fakes {
		dirs = append(dirs, f.Dir())
	}
	t.Setenv("PATH", strings.Join(dirs, ":")+":"+t.TempDir()+":/usr/bin:/bin")
}

// fastHC is an HC wired to a fake hc, with every duration shrunk to test scale.
func fastHC(t *testing.T) (*HC, *herdrtest.Fake) {
	t.Helper()
	fake := herdrtest.NewHC(t)
	return &HC{
		Bin: fake.Bin(), AppBin: "/nonexistent/herdr-app",
		CallTimeout:    2 * time.Second,
		SendRetryEvery: 10 * time.Millisecond, SendRetryFor: 120 * time.Millisecond, SendTotal: 400 * time.Millisecond,
	}, fake
}
