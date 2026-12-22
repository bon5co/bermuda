package statefs

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestV4StoreIDIsTheDirectoryNotHowItIsWritten(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "store")
	before := V4StoreID(dir) // a store that is about to be created
	if !regexp.MustCompile("^[0-9a-f]{8}$").MatchString(before) {
		t.Fatalf("id %q, want 8 hex digits: it goes into a terminal's label and name", before)
	}
	if err := os.Mkdir(dir, Dir); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("no symlinks here:", err)
	}
	for name, same := range map[string]string{
		"once it exists": dir, "through a link": link, "with a trailing slash": dir + "/", "not cleaned": filepath.Join(root, "x") + "/../store",
	} {
		if got := V4StoreID(same); got != before {
			t.Errorf("%s: %s, want %s", name, got, before)
		}
	}
	if V4StoreID(filepath.Join(root, "other")) == before {
		t.Error("two directories have one id")
	}
}
