package statefs

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
)

// V4DefaultDir is where a store lives when nothing says otherwise, ~/.bermuda. It
// is "" when there is no home directory. Resolved on every call rather than
// cached, so a test can point $HOME somewhere of its own.
func V4DefaultDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".bermuda")
}

// V4Resolve cleans a path and follows symlinks as far as the filesystem allows.
// A path that does not exist yet still cleans, which matters for a store that is
// about to be created: it has to come out the same before and after.
func V4Resolve(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	// EvalSymlinks requires the whole path to exist. A store about to be
	// created still has to resolve its existing parents, especially /tmp and
	// /var/tmp on macOS. Walk back to an existing ancestor and restore only
	// the missing suffix; leave other resolution errors unchanged.
	ancestor := abs
	var missing []string
	for {
		real, err := filepath.EvalSymlinks(ancestor)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				real = filepath.Join(real, missing[i])
			}
			return real
		}
		parent := filepath.Dir(ancestor)
		if !os.IsNotExist(err) || parent == ancestor {
			return abs
		}
		missing = append(missing, filepath.Base(ancestor))
		ancestor = parent
	}
}

// V4StoreID is a short name for the store in a state directory: the same for every
// way of writing the same directory, and nothing that shows the path.
func V4StoreID(dir string) string {
	sum := sha256.Sum256([]byte(V4Resolve(dir)))
	return hex.EncodeToString(sum[:4])
}
