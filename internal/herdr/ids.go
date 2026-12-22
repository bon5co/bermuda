package herdr

import (
	"os"
	"strings"
)

// Every id the hc backend hands out is prefixed "hc:", and the TUI backend
// never produces one. The prefix is how a caller holding an id tells whose it
// is: a run whose tab is "hc:t7" belongs to the hc backend, one whose tab is
// "w1R:t7" to the TUI backend, and neither backend resolves, closes or parks
// the other's. Without it two backends sharing one store would each call the
// other's runs orphaned.

// IDPrefix marks an id as the hc backend's.
const IDPrefix = "hc:"

// VirtualSpacePrefix marks a space that exists only in bermuda's own record
// ("hc:vs-<slug>"), as opposed to one in herdr-app's layout ("hc:<space id>").
const VirtualSpacePrefix = IDPrefix + "vs-"

// IsHCID reports whether id is one the hc backend handed out.
func IsHCID(id string) bool { return strings.HasPrefix(id, IDPrefix) }

// HCID prefixes a bare hc address or space id: "t7" becomes "hc:t7". An id that
// already carries the prefix is returned as it is, and "" stays "" so an
// absent id is never mistaken for a present one.
func HCID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || IsHCID(raw) {
		return raw
	}
	return IDPrefix + raw
}

// TrimHCID strips the prefix, giving what hc itself is addressed with. An id
// without the prefix is returned as it is.
func TrimHCID(id string) string { return strings.TrimPrefix(strings.TrimSpace(id), IDPrefix) }

// IsVirtualSpaceID reports whether id names a virtual space.
func IsVirtualSpaceID(id string) bool { return strings.HasPrefix(id, VirtualSpacePrefix) }

// VirtualSpaceID is the id of the virtual space with this slug. The slug is
// used as given: use Slug to make one from a label.
func VirtualSpaceID(slug string) string { return VirtualSpacePrefix + slug }

// Slug turns a label into something safe to put after "hc:vs-": lower case,
// letters and digits, single dashes between them. An empty result is returned
// as "space" so an id is never just the prefix.
func Slug(label string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(label) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		default:
			if b.Len() > 0 && !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	out := strings.TrimRight(b.String(), "-")
	if out == "" {
		return "space"
	}
	return out
}

// Owns reports whether an id belongs to the named backend ("tui" or "hc").
//
// An empty id belongs to everybody: it says nothing, so nothing in it is
// foreign. That keeps rows written before any backend recorded an id from being
// treated as someone else's.
func Owns(backend, id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return true
	}
	if backend == NameHC {
		return IsHCID(id)
	}
	return !IsHCID(id)
}

// SelfID is this process's own pane or terminal id under the named backend:
// $HERDR_PANE_ID for the TUI, hc:$HC_TERMINAL_ID for hc. It is "" when the
// process is not inside one.
func SelfID(backend string) string {
	if backend == NameHC {
		return HCID(os.Getenv("HC_TERMINAL_ID"))
	}
	return strings.TrimSpace(os.Getenv("HERDR_PANE_ID"))
}
