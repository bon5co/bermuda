package mention

import "os"

// Which terminal a test runs in must not decide what it asserts. Me reads the
// variables herdr and herdr-core inject, so a developer running the suite from
// inside either would see the speaker's own id in tests that expect none, and an
// assertion about "no pane in the environment" would depend on where it ran.
//
// They are cleared for the whole test binary. A test that wants a pane or a
// terminal sets its own with t.Setenv, which overrides this and is undone when
// the test ends.
func init() {
	for _, k := range []string{"HERDR_PANE_ID", "HC_TERMINAL_ID"} {
		os.Unsetenv(k)
	}
}
