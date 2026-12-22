package mention

import (
	"strings"
	"testing"
)

// The warning about a refused @all is read in the Herdr app too, where there are
// spaces and no workspaces.
func TestV4RefusedAllSpeaksOfSpaces(t *testing.T) {
	var b strings.Builder
	Report(&b, Result{Refused: []string{"all"}})
	if out := b.String(); strings.Contains(out, "workspace") || !strings.Contains(out, "your space's thread") {
		t.Errorf("warning = %q", out)
	}
}
