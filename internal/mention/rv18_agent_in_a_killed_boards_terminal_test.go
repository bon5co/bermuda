package mention

import (
	"context"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

// The board's terminal is left out of the live agents (S2.5) so that nothing is typed
// into the board. A board ended with kill -9 leaves bermuda.board=1 on the shell it ran
// in, and the agent started there next is nobody a mention can reach, although "thread
// register" told it "@ada now reaches it". On the herdr TUI the board is known by the
// program that reports (herdrcli.IsBoardAgent), so the next agent in that pane is
// reached. On hc the board reports app "bermuda" since R12, which tells the two apart.
func TestRV18AnAgentInTheTerminalAKilledBoardLeftIsReachable(t *testing.T) {
	for name, tc := range map[string]struct{ app, want string }{
		"claude, after the board was killed": {"claude-code", "hc:t1"},
		"control: the board itself":          {"bermuda", ""},
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := hcHerd(t)
			fake.OnRPC("terminal.list", herdrtest.Result(`{"hidden_finished":0,"machines":[],"terminals":[
			  {"address":"t1","state":"live","turn":0,"cwd":"/work","status":{"app":"`+tc.app+`","state":"idle"},"reported":true,
			   "labels":{"bermuda.name":"ada","bermuda.board":"1","bermuda.anchor":"1"}}]}`))
			r, err := Deliver(context.Background(), h, Message{Thread: "global", Author: "bo", Body: "@ada hello"}, Self{Name: "bo"})
			if err != nil {
				t.Fatal(err)
			}
			if got := targets(r); got != tc.want {
				t.Errorf("@ada was typed into %q, want %q", got, tc.want)
			}
		})
	}
}
