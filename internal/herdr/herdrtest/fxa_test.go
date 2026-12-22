package herdrtest

import "testing"

// A held rule is not there until it is released; then it wins like any newer rule.
func TestFAHeldRuleIsOutOfPlayUntilReleased(t *testing.T) {
	f := NewHC(t)
	f.OnCLI("send", Out("before"))
	release := f.OnCLI("send", Out("after")).FaHeld()
	if out, _, _ := run(t, f, "", "send", "t7", "hi"); out != "before" {
		t.Errorf("a held rule answered: %q", out)
	}
	release()
	if out, _, _ := run(t, f, "", "send", "t7", "hi"); out != "after" {
		t.Errorf("a released rule did not answer: %q", out)
	}
}
