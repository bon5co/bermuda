package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/store"
)

// S4.7: bermuda ensure and bermuda daemon start and work under the hc backend
// with no herdr TUI installed. The binary is built and run for real, with a PATH
// that holds a stand-in hc and no herdr at all, and with nothing in the
// environment that names a backend, so the selection is the one a hook-started
// daemon makes: herdr does not answer, hc does.

// s47Seed is a state directory holding one run of the hc backend whose terminal
// has finished, which is what a restart of the scheduler has to put right.
func s47Seed(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.PutRun(context.Background(), store.Run{
		ID: "r-hc", JobID: "j", Outcome: "running", AgentName: "bm-j-r-hc", TabID: "hc:t5",
		RunDir: dir + "/runs/r-hc", StartedAt: time.Now().Add(-time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func s47Fake(t *testing.T) *herdrtest.Fake {
	t.Helper()
	fake := herdrtest.NewHC(t)
	fake.OnCLI("server status", herdrtest.Out(`{"running":true}`))
	fake.OnRPC("doc.get", herdrtest.Result(thrAppDoc)).Contains(`"name":"herdr-app"`)
	fake.OnRPC("doc.get", herdrtest.Result(thrSpacesDoc)).Contains(`"name":"bermuda-spaces"`)
	fake.OnRPC("terminal.get", herdrtest.Result(spcTermJSON("t5", "finished", "/w", map[string]string{"bermuda.run": "r-hc"})))
	fake.OnRPC("terminal.list", spcTermsReply())
	return fake
}

func s47Env(fake *herdrtest.Fake, dir string) map[string]string {
	return map[string]string{
		"PATH":              fake.Dir() + ":/usr/bin:/bin", // an hc, and no herdr
		"BERMUDA_STATE_DIR": dir,
		// What makes dir a scratch store to the binary. On macOS the temp directory
		// is a per-user one only this variable names; without it the detached start is
		// not refused and "ensure" races a real scheduler for the run.
		"TMPDIR": os.TempDir(),
	}
}

func s47Run(t *testing.T, dir, id string) store.Run {
	t.Helper()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	runs, err := s.Runs(context.Background(), "", 20)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("run %s not found", id)
	return store.Run{}
}

// fbStopPair makes sure no scheduler this test's binary started outlives the test:
// at cleanup it runs "bermuda stop" and waits for every process that was spawned to
// be gone. Call it before the first command that may start one.
//
// Neither half is enough alone. The state directory going away does end an
// abandoned pair, but not one still starting up when it goes: the sentinel's lock
// file brings the directory back, and the daemon then watches a store that looks
// present, for ever, holding a lock nobody can find. And "stop" signals only who
// holds a lock by now. So the pids are read from the record every detached start
// leaves in $HOME/.bermuda, which env is pointed at a directory of this test's for.
func fbStopPair(t *testing.T, bin string, env map[string]string) {
	t.Helper()
	home := t.TempDir()
	env["HOME"] = home
	t.Cleanup(func() {
		thrExec(t, bin, env, "stop")
		alive := func() (pids []int) {
			f, err := os.Open(filepath.Join(home, ".bermuda", "strays.jsonl"))
			if err != nil {
				return nil // nothing was ever started
			}
			defer f.Close()
			for _, r := range readStrays(f) {
				if pidAlive(r.PID) {
					pids = append(pids, r.PID)
				}
			}
			return pids
		}
		deadline := time.Now().Add(10 * time.Second)
		for len(alive()) > 0 && time.Now().Before(deadline) {
			// Again, for one that took its lock after the last look.
			thrExec(t, bin, env, "stop")
			time.Sleep(100 * time.Millisecond)
		}
		for _, pid := range alive() {
			t.Errorf("a scheduler this test started is still running: pid %d", pid)
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
			}
		}
	})
}

func TestEnsureWorksUnderHCWithNoHerdrInstalled(t *testing.T) {
	bin := thrBinary(t)
	for _, name := range []string{"herdr"} {
		if p, err := lookPathIn("/usr/bin:/bin", name); err == nil {
			t.Skipf("%s is installed at %s: the test needs a machine without it", name, p)
		}
	}
	dir := s47Seed(t)
	fake := s47Fake(t)

	// No scratch-store override: the detached start is refused for a temp
	// directory, which leaves ensure to do the rest of its work — the part that
	// talks to herdr.
	env := s47Env(fake, dir)
	fbStopPair(t, bin, env)
	r := thrExec(t, bin, env, "ensure")
	if r.code != 0 {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", r.code, r.stdout, r.stderr)
	}
	if !strings.Contains(r.stdout, "reconciled 1 run(s)") {
		t.Errorf("stdout %q, want the hc run reconciled", r.stdout)
	}
	if got := s47Run(t, dir, "r-hc"); got.Outcome != "done" {
		t.Errorf("run = %+v, want done: its terminal finished", got)
	}
	if strings.Contains(r.stderr, "herdr") && !strings.Contains(r.stderr, "refusing to start") {
		t.Errorf("stderr %q mentions herdr", r.stderr)
	}
	if strings.Contains(r.stderr, "no herdr found") || strings.Contains(r.stderr, "executable file not found") {
		t.Errorf("stderr %q: ensure looked for a herdr", r.stderr)
	}
}

func TestDaemonStartedByEnsureWorksUnderHCWithNoHerdrInstalled(t *testing.T) {
	bin := thrBinary(t)
	if p, err := lookPathIn("/usr/bin:/bin", "herdr"); err == nil {
		t.Skipf("herdr is installed at %s", p)
	}
	dir := s47Seed(t)
	fake := s47Fake(t)
	env := s47Env(fake, dir)
	env["BERMUDA_ALLOW_SCRATCH_DAEMON"] = "1"
	t.Setenv("BERMUDA_STATE_DIR", dir)

	fbStopPair(t, bin, env)
	r := thrExec(t, bin, env, "ensure")
	if r.code != 0 {
		t.Fatalf("exit %d\nstdout %q\nstderr %q", r.code, r.stdout, r.stderr)
	}

	// The scheduler is up, it resolved the run it found, and it opened a thread
	// for every space: the herdr-app layout's and the virtual one.
	want := []string{"hc:spa1", "hc:spa2", "hc:vs-nightly"}
	deadline := time.Now().Add(20 * time.Second)
	var run store.Run
	var have map[string]bool
	for time.Now().Before(deadline) {
		run = s47Run(t, dir, "r-hc")
		have = map[string]bool{}
		if s, err := store.Open(dir); err == nil {
			ths, _ := s.Threads(context.Background())
			for _, th := range ths {
				have[th.WorkspaceID] = true
			}
			s.Close()
		}
		if run.Outcome == "done" && have[want[0]] && have[want[1]] && have[want[2]] {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !Running() {
		t.Error("no scheduler is running")
	}
	if run.Outcome != "done" {
		t.Errorf("run = %+v, want done", run)
	}
	for _, id := range want {
		if !have[id] {
			t.Errorf("no thread for %s; have %v", id, have)
		}
	}
	log, _ := os.ReadFile(dir + "/bermuda.log")
	if !strings.Contains(string(log), "daemon started") {
		t.Errorf("log %q: no daemon started", log)
	}
	for _, bad := range []string{"no herdr found", "executable file not found", "exec: \"herdr\""} {
		if strings.Contains(string(log), bad) {
			t.Errorf("log mentions %q:\n%s", bad, log)
		}
	}
}

// lookPathIn finds a program in a PATH-style list of directories.
func lookPathIn(dirs, name string) (string, error) {
	for _, d := range strings.Split(dirs, ":") {
		p := d + "/" + name
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", os.ErrNotExist
}
