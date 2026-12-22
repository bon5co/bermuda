package mention

import (
	"context"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

// A mention is for an agent. Once the agent has exited and its terminal is back at
// the shell, nobody answers to its name, as on the herdr TUI: herdr frees the name
// when the agent leaves the pane and lists the pane no longer. On hc the label stays,
// so the message is typed at a shell prompt with Enter behind it, and bash runs what
// follows a ";" or a line break in it.
//
// The terminal is as hc 0.1.23 reports it after "thread register --as ada", the end
// of the agent, and the shell coming back: the status is gone, "reported" says there
// was one. (A terminal that never reported a status and carries a name is S2.5's
// case and not this one.)
func TestRV14AMentionIsNotTypedIntoTheShellAnAgentLeftBehind(t *testing.T) {
	h, fake := hcHerd(t)
	fake.OnRPC("terminal.list", herdrtest.Result(`{"hidden_finished":0,"machines":[],"terminals":[
	  {"address":"t1","state":"live","turn":3,"cwd":"/work","status":null,"reported":true,
	   "foreground":{"name":"bash","cwd":"/work","argv":["bash","-i"]},"labels":{"bermuda.name":"ada"}}]}`))
	r, err := Deliver(context.Background(), h, Message{Thread: "global", Author: "bo", Body: "@ada rerun it; make deploy"}, Self{Name: "bo"})
	if err != nil {
		t.Fatal(err)
	}
	if sends := fake.CLI("send"); len(sends) != 0 {
		t.Errorf("typed into a shell: %q", sends[0].Args)
	}
	if len(r.Missed) != 1 || r.Missed[0] != "ada" {
		t.Errorf("missed %q, delivered to %q: want nobody live answers to @ada", r.Missed, targets(r))
	}
}
