package main

import "os"

// Unit tests of the thread commands must never reach a herdr that is really
// running, and the one they could reach by accident is the one the developer is
// sitting in. A test that posts as "tester" announces that name, which renames
// the pane it runs in (herdr agent rename, or under herdr-core a label on the
// terminal), and from then on the developer's own agent answers to @tester and
// not to its own name.
//
// So the variables that say "this process is inside a herdr pane or terminal" are
// cleared for the whole test binary, and hc is pointed at nothing. A test that
// wants a pane or a terminal sets its own with t.Setenv, which overrides these
// and is undone when the test ends; a fake hc comes from internal/herdr/herdrtest.
func init() {
	for _, k := range []string{"HERDR_PANE_ID", "HC_TERMINAL_ID"} {
		os.Unsetenv(k)
	}
	os.Setenv("BERMUDA_HC_BIN", "/nonexistent/bermuda-test-hc")
	os.Setenv("BERMUDA_HERDR_APP_BIN", "/nonexistent/bermuda-test-herdr-app")
}
