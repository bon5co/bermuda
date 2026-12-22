package herdrtest

import (
	"fmt"
	"strings"
	"testing"
)

// R9: the stub numbers its call directories 1, 2, 3 ... in arrival order, and
// the kit hands them back in that order however many there are. Sorted as text,
// the tenth process came back before the second.

func fxRunMany(t *testing.T, f *Fake, from, to int) {
	t.Helper()
	for n := from; n <= to; n++ {
		run(t, f, "", "send", fmt.Sprintf("t%d", n), "hi")
	}
}

func TestFXProcessesAndCLICallsAreInTrueOrderPastNine(t *testing.T) {
	f := NewHC(t)
	f.OnCLI("send", Out("ok"))
	fxRunMany(t, f, 1, 14)

	procs := f.Processes()
	if len(procs) != 14 {
		t.Fatalf("Processes = %d, want 14", len(procs))
	}
	for i, p := range procs {
		if want := fmt.Sprintf("t%d", i+1); len(p.Args) < 2 || p.Args[1] != want {
			t.Errorf("Processes()[%d] = %v, want send %s: the order is the arrival order", i, p.Args, want)
		}
	}
	calls := f.CLI("send")
	if len(calls) != 14 {
		t.Fatalf("CLI(send) = %d, want 14", len(calls))
	}
	for i, c := range calls {
		if want := fmt.Sprintf("t%d", i+1); c.Args[1] != want {
			t.Errorf("CLI(send)[%d] = %v, want %s", i, c.Args, want)
		}
	}
	all := f.Calls()
	for i, c := range all {
		if want := fmt.Sprintf("t%d", i+1); c.Args[1] != want {
			t.Errorf("Calls()[%d] = %v, want %s", i, c.Args, want)
		}
	}
}

// A process that carries several JSON-RPC requests keeps its place among the
// others: the requests come out where the process ran, not where its directory
// would sort as text.
func TestFXRPCCallsKeepTheirPlaceAmongMoreThanNineProcesses(t *testing.T) {
	f := NewHC(t)
	f.OnCLI("send", Out("ok"))
	f.OnRPC("terminal.get", Result(`{"address":"t1"}`))
	f.OnRPC("terminal.list", Result(`{"terminals":[]}`))

	fxRunMany(t, f, 1, 9)
	// The tenth process is a connect with two requests.
	run(t, f, `{"jsonrpc":"2.0","id":1,"method":"terminal.get","params":{"target":"t1"}}
{"jsonrpc":"2.0","id":2,"method":"terminal.list","params":{}}
`, "connect")
	fxRunMany(t, f, 10, 13)

	var got []string
	for _, c := range f.Calls() {
		if c.RPC {
			got = append(got, "rpc:"+c.Method)
		} else {
			got = append(got, c.Args[1])
		}
	}
	want := "t1,t2,t3,t4,t5,t6,t7,t8,t9,rpc:terminal.get,rpc:terminal.list,t10,t11,t12,t13"
	if strings.Join(got, ",") != want {
		t.Errorf("Calls() = %s\nwant     %s", strings.Join(got, ","), want)
	}
	rpcs := f.RPC("")
	if len(rpcs) != 2 || rpcs[0].Method != "terminal.get" || rpcs[1].Method != "terminal.list" {
		t.Errorf("RPC() = %v", rpcs)
	}
	if n := len(f.Processes()); n != 14 {
		t.Errorf("Processes = %d, want 14 (the connect is one process)", n)
	}
}

// The comparison itself: numbers by value, then anything else by text.
func TestFXCallLessOrdersNumbersByValue(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"2", "10", true},
		{"10", "2", false},
		{"9", "10", true},
		{"11", "11", false},
		{"1", "x", true},
		{"x", "1", false},
		{"a", "b", true},
	}
	for _, tc := range cases {
		if got := fxCallLess(tc.a, tc.b); got != tc.want {
			t.Errorf("fxCallLess(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}
