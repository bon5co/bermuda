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

// S4.2: "Close kills and removes every live terminal labelled with the space." The
// evidence terminal of a parked run is where a person types "bermuda flow close"; that
// terminal is ended last, and ending it ends bermuda, so the removal never happens
// and a finished terminal stays in "hc ls --all" (seen on hc 0.1.23, terminal t66).
//
// The stand-in hc keeps the state of that one terminal, t8, in a file, and "kill t8" ends
// the bermuda process in it, as the hangup of a real terminal does.
func TestRV19CloseTypedInTheSpacesOwnTerminalRemovesItToo(t *testing.T) {
	if pidFile := os.Getenv("RV19_PID_FILE"); pidFile != "" { // the bermuda typed into t8
		if err := os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			t.Fatal(err)
		}
		// The package's init pointed these at nothing for the whole test binary.
		os.Setenv("BERMUDA_HC_BIN", os.Getenv("RV19_HC"))
		os.Setenv("HC_TERMINAL_ID", "t8")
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
term='{"address":"t8","state":"'$state'","cwd":"/runs/r1","status":null,"labels":{"bermuda.space":"`+fbSpaceID+`","bermuda.owned":"1"}}'
case "$1" in
connect)
  while IFS= read -r line; do
    id=${line#*'"id":'}; id=${id%%,*}
    case "$line" in
    *'"terminal.list"'*) [ "$state" = gone ] && term=; r='"result":{"terminals":['$term']}' ;;
    *'"terminal.get"'*) r='"result":'$term
      [ "$state" = gone ] && r='"error":{"code":-32000,"message":"no terminal","data":{"kind":"not_found"}}' ;;
    *'"doc.get"'*) r='"result":'$(cat "$D/doc") ;;
    *'"doc.set"'*) echo '{"value":{"spaces":{}},"version":3}' > "$D/doc"; r='"result":{"version":3}' ;;
    esac
    printf '{"jsonrpc":"2.0","id":%s,%s}\n' "$id" "$r"
  done ;;
kill) echo finished > "$D/state"; kill -9 "$(cat "$D/pid")"; echo '{}' ;;
rm) echo gone > "$D/state"; echo '{}' ;;
esac
`, 0o755)

	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "RV19_PID_FILE="+filepath.Join(dir, "pid"), "RV19_HC="+hc,
		"BERMUDA_HERDR=hc")
	_ = cmd.Run() // it is killed with its terminal

	doc, _ := os.ReadFile(filepath.Join(dir, "doc"))
	if strings.Contains(string(doc), fbSpaceID) {
		t.Fatalf("the space is still on record: %s", doc)
	}
	var state string
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		b, _ := os.ReadFile(filepath.Join(dir, "state"))
		if state = strings.TrimSpace(string(b)); state == "gone" {
			return
		}
	}
	t.Errorf("t8 is %q: it was ended and never removed, and nothing names its space any more", state)
}
