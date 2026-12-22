package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// R33: "flow close typed inside the space does everything else first (entry, other
// terminals, thread, its message) and leaves the kill and rm of its own terminal to a
// detached process that outlives it."
//
// A terminal started from the space's evidence terminal ("hc run --bg claude" typed
// there) is inside the space by S2.2 (c), but carries none of its labels. hc ends it
// with its parent unless --outlive-parent was given. The close takes the parent for just
// another terminal of the space and ends it first, which ends the close itself: the
// entry, the thread, the message and the removal of the terminal are all left undone
// (seen on hc 0.1.23, evidence terminal t8c, child t8d).
//
// The stand-in hc keeps the state of the evidence terminal, t8, in a file. bermuda runs
// in t9, its child, so "kill t8" and "kill t9" both end the bermuda process.
func TestRV22CloseTypedInAChildOfTheEvidenceTerminalIsNotCutShort(t *testing.T) {
	if pidFile := os.Getenv("RV22_PID_FILE"); pidFile != "" { // the bermuda typed into t9
		if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := os.Create(os.Getenv("RV22_OUT"))
		if err != nil {
			t.Fatal(err)
		}
		os.Stdout = out
		// The package's init pointed these at nothing for the whole test binary.
		os.Setenv("BERMUDA_HC_BIN", os.Getenv("RV22_HC"))
		os.Setenv("HC_TERMINAL_ID", "t9")
		_ = flowClose([]string{"r1"})
		return
	}
	s := flowStore(t)
	fbParkedRow(t, s, fbSpaceID, "parked")
	dir := t.TempDir()
	put := func(name, content string, mode os.FileMode) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	put("state", "live", 0o600)
	put("doc", `{"value":{"spaces":{"`+fbSpaceID+`":{"label":"FLOWS:heals:abc123"}}},"version":2}`, 0o600)
	hc := put("hc", `#!/bin/sh
D='`+dir+`'
IFS= read -r state < "$D/state"
t8='{"address":"t8","state":"'$state'","cwd":"/runs/r1","status":null,"parent":null,"labels":{"bermuda.space":"`+fbSpaceID+`","bermuda.owned":"1"}}'
t9='{"address":"t9","state":"live","cwd":"/runs/r1","status":null,"parent":"t8","die_with_parent":true,"labels":{}}'
none='"error":{"code":-32000,"message":"no terminal","data":{"kind":"not_found"}}'
case "$1" in
connect)
  while IFS= read -r line; do
    id=${line#*'"id":'}; id=${id%%,*}
    case "$line" in
    *'"terminal.list"'*'bermuda.space'*) [ "$state" = gone ] && t8=; r='"result":{"terminals":['$t8']}' ;;
    *'"terminal.list"'*) if [ "$state" = gone ]; then r='"result":{"terminals":['$t9']}'; else r='"result":{"terminals":['$t8','$t9']}'; fi ;;
    *'"terminal.get"'*'"t9"'*) r='"result":'$t9 ;;
    *'"terminal.get"'*) r='"result":'$t8; [ "$state" = gone ] && r=$none ;;
    *'"doc.get"'*'"herdr-app"'*) r='"result":{"value":{"spaces":[]},"version":1}' ;;
    *'"doc.get"'*) r='"result":'$(cat "$D/doc") ;;
    *'"doc.set"'*) echo '{"value":{"spaces":{}},"version":3}' > "$D/doc"; r='"result":{"version":3}' ;;
    esac
    printf '{"jsonrpc":"2.0","id":%s,%s}\n' "$id" "$r"
  done ;;
kill) [ "$2" = t8 ] && echo finished > "$D/state"; kill -9 "$(cat "$D/pid")"; echo '{}' ;;
rm) [ "$2" = t8 ] && echo gone > "$D/state"; echo '{}' ;;
esac
`, 0o755)

	outFile := filepath.Join(dir, "out")
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "RV22_PID_FILE="+filepath.Join(dir, "pid"), "RV22_HC="+hc,
		"RV22_OUT="+outFile, "BERMUDA_HERDR=hc")
	_ = cmd.Run() // it may be killed with its terminal, once it has nothing left to do

	if doc, _ := os.ReadFile(filepath.Join(dir, "doc")); strings.Contains(string(doc), fbSpaceID) {
		t.Errorf("the space is still on record: %s", strings.TrimSpace(string(doc)))
	}
	if fbThreadOpen(t, s, fbSpaceID) {
		t.Error("the thread of the space is still open")
	}
	if out, _ := os.ReadFile(outFile); !strings.Contains(string(out), "closed the space of run r1") {
		t.Errorf("printed %q, want the message", out)
	}
	var state string
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		b, _ := os.ReadFile(filepath.Join(dir, "state"))
		if state = strings.TrimSpace(string(b)); state == "gone" {
			return
		}
	}
	t.Errorf("t8 is %q: it was ended and never removed", state)
}
