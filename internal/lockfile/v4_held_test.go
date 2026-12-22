package lockfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestV4HeldSaysWhoHoldsItAndMakesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "daemon.lock")
	if V4Held(path) {
		t.Error("held with no lock file")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("asking made %s", dir)
	}
	lock, err := Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	if !V4Held(path) {
		t.Error("not held while somebody holds it")
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	if !V4Held(path) {
		t.Error("not held, read through a file that cannot be written")
	}
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	if V4Held(path) {
		t.Error("held after it was let go, read through a file that cannot be written")
	}
}
