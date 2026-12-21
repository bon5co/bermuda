package herdr

import (
	"os"
	"strings"
	"sync"
	"time"
)

// sharedTTL is how long a selection is reused. Selection can spawn two
// processes, and the daemon builds a backend every tick and a CLI call several;
// herdr.Backend is cheap to keep and rarely changes under a running process.
// Short, because a herdr that was down and came back should be noticed.
const sharedTTL = 15 * time.Second

// selectionEnv is every variable Select reads, plus PATH (which decides what
// "herdr" and "hc" are): the cache key. A process whose environment changes
// gets a fresh selection, which is also what keeps tests that set variables
// from seeing each other's answer.
var selectionEnv = []string{EnvBackend, "HERDR_BIN_PATH", "HC_TERMINAL_ID", "HERDR_PANE_ID",
	"HERDR_SOCKET_PATH", EnvHCBin, EnvHerdrAppBin, "PATH"}

var shared struct {
	sync.Mutex
	key string
	at  time.Time
	b   Backend
}

func sharedKey() string {
	var b strings.Builder
	for _, k := range selectionEnv {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(os.Getenv(k))
		b.WriteByte(0)
	}
	return b.String()
}

// Shared is the backend for this process: Select's answer, reused for a few
// seconds while the environment is unchanged. When nothing answers, or
// BERMUDA_HERDR is invalid, it returns Down(err): a Backend whose every call
// returns that error, so callers need no second path for "no herdr".
//
// It never returns nil, and never a typed nil inside the interface: callers
// test the interface for nil to mean "no herdr", and that test has to keep
// meaning what it meant.
func Shared() Backend {
	shared.Lock()
	defer shared.Unlock()
	key := sharedKey()
	if shared.b != nil && shared.key == key && time.Since(shared.at) < sharedTTL {
		return shared.b
	}
	sel, err := Select()
	if err != nil {
		shared.b = Down(err)
	} else {
		shared.b = sel.Backend
	}
	shared.key, shared.at = key, time.Now()
	return shared.b
}

// ResetShared drops the cached selection. Tests that change what the probes
// would answer without changing the environment call it.
func ResetShared() {
	shared.Lock()
	defer shared.Unlock()
	shared.b, shared.key = nil, ""
}
