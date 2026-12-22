package herdr

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

func TestRPCSendsOneRequestLineAndDecodesTheResult(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(`{"address":"t7","state":"live"}`))

	var out struct {
		Address string `json:"address"`
		State   string `json:"state"`
	}
	if err := h.RPC(context.Background(), "terminal.get", map[string]string{"terminal": "t7"}, &out); err != nil {
		t.Fatalf("RPC: %v", err)
	}
	if out.Address != "t7" || out.State != "live" {
		t.Errorf("decoded %+v", out)
	}
	calls := fake.Calls()
	if len(calls) != 1 || calls[0].Args[0] != "connect" {
		t.Fatalf("calls = %+v, want one hc connect", calls)
	}
	want := `{"jsonrpc":"2.0","id":1,"method":"terminal.get","params":{"terminal":"t7"}}`
	if calls[0].Stdin != want {
		t.Errorf("request line = %s, want %s", calls[0].Stdin, want)
	}
}

func TestRPCNilParamsAreAnEmptyObjectAndNilOutDiscards(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("server.status", herdrtest.Result("{}"))
	if err := h.RPC(context.Background(), "server.status", nil, nil); err != nil {
		t.Fatal(err)
	}
	if got := fake.RPC("server.status")[0].Stdin; !strings.HasSuffix(got, `"params":{}}`) {
		t.Errorf("request = %s", got)
	}
}

// An error response becomes a *CallError whose kind is data.kind: that is what
// callers branch on.
func TestRPCErrorCarriesDataKind(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", `no terminal "t9"`))
	err := h.RPC(context.Background(), "terminal.get", map[string]string{"terminal": "t9"}, nil)

	var ce *CallError
	if !errors.As(err, &ce) {
		t.Fatalf("err = %v (%T)", err, err)
	}
	if ce.Kind != "not_found" || ce.Message != `no terminal "t9"` || ce.ExitCode != 0 {
		t.Errorf("CallError = %+v", ce)
	}
	if !strings.Contains(err.Error(), "hc connect terminal.get") {
		t.Errorf("error %q does not name the method", err)
	}
	if !IsNotFound(err) {
		t.Error("IsNotFound false")
	}
}

func TestRPCUnknownMethodFromTheServer(t *testing.T) {
	h, _ := fastHC(t) // the fake has no rule: it answers unknown_method
	err := h.RPC(context.Background(), "nosuch.method", nil, nil)
	if !IsKind(err, "unknown_method") {
		t.Fatalf("err = %v", err)
	}
}

func TestRPCMultiAnswersInOrderThroughOneProcess(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("doc.get", herdrtest.Result(`{"value":null,"version":0}`))
	fake.OnRPC("terminal.list", herdrtest.Result(`{"terminals":[]}`))

	res, err := h.RPCMulti(context.Background(), []RPCCall{
		{Method: "terminal.list", Params: map[string]any{}},
		{Method: "doc.get", Params: map[string]string{"name": "herdr-app"}},
	})
	if err != nil {
		t.Fatalf("RPCMulti: %v", err)
	}
	if len(res) != 2 || string(res[0]) != `{"terminals":[]}` || string(res[1]) != `{"value":null,"version":0}` {
		t.Errorf("results = %s", res)
	}
	if n := len(fake.Processes()); n != 1 {
		t.Errorf("hc connect started %d times, want 1", n)
	}
	rpcs := fake.RPC("")
	if len(rpcs) != 2 || !strings.Contains(rpcs[0].Stdin, `"id":1,"method":"terminal.list"`) ||
		!strings.Contains(rpcs[1].Stdin, `"id":2,"method":"doc.get"`) {
		t.Errorf("requests = %+v", rpcs)
	}
}

func TestRPCMultiFailsOnTheFirstErrorAnswer(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(`{"terminals":[]}`))
	fake.OnRPC("doc.set", herdrtest.RPCError("conflict", "at version 3, not 2"))
	_, err := h.RPCMulti(context.Background(), []RPCCall{{Method: "terminal.list"}, {Method: "doc.set"}})
	if !IsKind(err, "conflict") {
		t.Fatalf("err = %v", err)
	}
}

func TestRPCMultiWithNoCalls(t *testing.T) {
	h, fake := fastHC(t)
	res, err := h.RPCMulti(context.Background(), nil)
	if err != nil || res != nil || len(fake.Calls()) != 0 {
		t.Fatalf("res = %v, err = %v, calls = %v", res, err, fake.Calls())
	}
}

func TestRPCResultThatDoesNotDecode(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", herdrtest.Result(`"a string"`))
	var out struct{ Address string }
	err := h.RPC(context.Background(), "terminal.get", nil, &out)
	if err == nil || !strings.Contains(err.Error(), "decode result") {
		t.Fatalf("err = %v", err)
	}
}

func TestRPCWhenHCCannotStart(t *testing.T) {
	h := &HC{Bin: "/nonexistent/hc"}
	err := h.RPC(context.Background(), "terminal.list", nil, nil)
	if !IsKind(err, "exec") {
		t.Fatalf("err = %v, want the exec failure, not a missing reply", err)
	}
}

func TestRPCHasADeadline(t *testing.T) {
	h, fake := fastHC(t)
	h.CallTimeout = 150 * time.Millisecond
	fake.OnRPC("terminal.list", herdrtest.Hang())
	start := time.Now()
	err := h.RPC(context.Background(), "terminal.list", nil, nil)
	if !IsKind(err, "timeout") || time.Since(start) > 2*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
}
