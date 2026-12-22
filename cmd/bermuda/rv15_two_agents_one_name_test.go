package main

import (
	"encoding/json"
	"testing"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

// A registered name is one agent's: it "is deliberate and singular"
// (internal/mention/deliver.go). On the herdr TUI "thread register" fails with
// agent_name_taken while another live agent holds the name. On hc nothing notices,
// and from then on every @ada is typed into both. Whichever way it is settled, by
// refusing or by moving the name, two live agents must not both hold it.
func TestRV15RegisteringANameAnotherLiveAgentHoldsDoesNotMakeTwo(t *testing.T) {
	_, fake := spcHC(t)
	t.Setenv("HC_TERMINAL_ID", "t5")
	t.Setenv("BERMUDA_THREAD_AGENT", "")
	const me = `{"address":"t5","state":"live","turn":1,"cwd":"/w","labels":{},"status":{"app":"claude-code","state":"idle"}}`
	const other = `{"address":"t6","state":"live","turn":4,"cwd":"/w","labels":{"bermuda.name":"ada"},"status":{"app":"claude-code","state":"idle"}}`
	fake.OnRPC("terminal.list", spcTermsReply(me, other))
	fake.OnRPC("terminal.get", herdrtest.Result(me))
	fake.OnRPC("terminal.get", herdrtest.Result(other)).Contains(`"t6"`)
	fake.OnRPC("terminal.label", herdrtest.Result(me))

	_, err := captureStdout(t, func() error { return threadRegister([]string{"--as", "ada"}) })
	took, freed := false, false
	for _, c := range fake.RPC("terminal.label") {
		var p struct {
			Terminal string            `json:"terminal"`
			Labels   map[string]string `json:"labels"`
		}
		if err := json.Unmarshal(c.Params, &p); err != nil {
			t.Fatal(err)
		}
		name, set := p.Labels["bermuda.name"]
		took = took || (p.Terminal == "t5" && name == "ada")
		freed = freed || (p.Terminal == "t6" && set && name == "")
	}
	if took && !freed {
		t.Errorf("t5 took the name ada (err %v) and t6, a live agent, still holds it: @ada now reaches both", err)
	}
}
