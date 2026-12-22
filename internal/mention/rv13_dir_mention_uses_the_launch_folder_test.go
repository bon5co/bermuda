package mention

import (
	"context"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

// S2.6: an agent with no registered name answers to the basename of its cwd, and
// that is "where the agent is working" (herdrcli.Agent.CWD). On hc a terminal's
// "cwd" is the folder it was launched in for ever; where its program is now is
// "foreground.cwd". The herdr TUI reports the current one.
func TestRV13DirectoryMentionFollowsTheAgentNotTheLaunchFolder(t *testing.T) {
	// Both were opened as a shell in one folder, then "cd" and "claude" were typed.
	moved := func(addr, launched, now string) string {
		return `{"address":"` + addr + `","state":"live","turn":1,"labels":{},"cwd":"` + launched +
			`","foreground":{"name":"claude","cwd":"` + now + `","argv":["claude"]},"status":{"app":"claude-code","state":"idle"}}`
	}
	for name, tc := range map[string]struct{ body, want string }{
		"reaches the agent working there":     {"@widget is the build green?", "hc:t1"},
		"not the one that was launched there": {"@gadget is the build green?", ""},
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := hcHerd(t)
			fake.OnRPC("terminal.list", herdrtest.Result(`{"hidden_finished":0,"machines":[],"terminals":[`+
				moved("t1", "/Users/x", "/Users/x/Projects/widget")+","+
				moved("t2", "/Users/x/Projects/gadget", "/Users/x/docs")+"]}"))
			r, err := Deliver(context.Background(), h, Message{Thread: "global", Author: "bo", Body: tc.body}, Self{Name: "bo"})
			if err != nil {
				t.Fatal(err)
			}
			if got := targets(r); got != tc.want {
				t.Errorf("%q was typed into %q, want %q", tc.body, got, tc.want)
			}
		})
	}
}
