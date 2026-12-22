package herdr

import (
	"testing"
)

func TestHCIDPrefixesBareAddresses(t *testing.T) {
	tests := []struct{ in, want string }{
		{"t7", "hc:t7"},
		{"hc:t7", "hc:t7"}, // already prefixed: never doubled
		{"  t7 ", "hc:t7"},
		{"spa5bd6", "hc:spa5bd6"},
		{"", ""}, // an absent id stays absent
	}
	for _, tc := range tests {
		if got := HCID(tc.in); got != tc.want {
			t.Errorf("HCID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsHCIDAndTrim(t *testing.T) {
	for id, want := range map[string]bool{"hc:t7": true, "hc:vs-nightly": true, "w1R:t7": false, "t7": false, "": false, "HC:t7": false} {
		if got := IsHCID(id); got != want {
			t.Errorf("IsHCID(%q) = %v, want %v", id, got, want)
		}
	}
	if got := TrimHCID("hc:t7"); got != "t7" {
		t.Errorf("TrimHCID(hc:t7) = %q", got)
	}
	if got := TrimHCID("w1R:t7"); got != "w1R:t7" {
		t.Errorf("TrimHCID left a TUI id altered: %q", got)
	}
	if got := TrimHCID(HCID("t7")); got != "t7" {
		t.Errorf("round trip = %q", got)
	}
}

func TestVirtualSpaceIDs(t *testing.T) {
	id := VirtualSpaceID("nightly")
	if id != "hc:vs-nightly" || !IsVirtualSpaceID(id) || !IsHCID(id) {
		t.Fatalf("VirtualSpaceID = %q", id)
	}
	// A real space is hc: but not virtual.
	if IsVirtualSpaceID("hc:spa5bd6") {
		t.Error("a real space id counted as virtual")
	}
	if IsVirtualSpaceID("vs-nightly") {
		t.Error("an unprefixed slug counted as a virtual space id")
	}
}

func TestSlug(t *testing.T) {
	tests := []struct{ in, want string }{
		{"Nightly Build", "nightly-build"},
		{"flow: verify/deploy", "flow-verify-deploy"},
		{"  --a--b--  ", "a-b"},
		{"UPPER_case9", "upper-case9"},
		{"", "space"},
		{"!!!", "space"},
	}
	for _, tc := range tests {
		if got := Slug(tc.in); got != tc.want {
			t.Errorf("Slug(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// A caller holding an id of the other backend treats it as not its own. An
// empty id says nothing, so nothing in it is foreign.
func TestOwns(t *testing.T) {
	tests := []struct {
		backend, id string
		want        bool
	}{
		{NameHC, "hc:t7", true},
		{NameHC, "w1R:t7", false},
		{NameHC, "t7", false},
		{NameTUI, "w1R:t7", true},
		{NameTUI, "hc:t7", false},
		{NameTUI, "hc:vs-x", false},
		{NameHC, "", true},
		{NameTUI, "", true},
		{NameTUI, "  ", true},
	}
	for _, tc := range tests {
		if got := Owns(tc.backend, tc.id); got != tc.want {
			t.Errorf("Owns(%q, %q) = %v, want %v", tc.backend, tc.id, got, tc.want)
		}
	}
}

func TestSelfID(t *testing.T) {
	t.Setenv("HERDR_PANE_ID", "w1R:pA")
	t.Setenv("HC_TERMINAL_ID", "t7")
	if got := SelfID(NameTUI); got != "w1R:pA" {
		t.Errorf("SelfID(tui) = %q", got)
	}
	if got := SelfID(NameHC); got != "hc:t7" {
		t.Errorf("SelfID(hc) = %q", got)
	}
	t.Setenv("HC_TERMINAL_ID", "")
	if got := SelfID(NameHC); got != "" {
		t.Errorf("SelfID(hc) with no terminal = %q, want empty", got)
	}
}

// The TUI backend must never produce an hc: id; the client's names are its own.
func TestTUIBackendNameIsTUI(t *testing.T) {
	var b Backend = herdrcliNew()
	if b.Name() != NameTUI {
		t.Fatalf("Name = %q", b.Name())
	}
	if (&HC{}).Name() != NameHC {
		t.Fatalf("HC Name != hc")
	}
	if Down(nil).Name() == NameTUI || Down(nil).Name() == NameHC {
		t.Fatalf("a down backend must not pose as either")
	}
}
