package main

import (
	"strings"
	"testing"
)

// docs/board.md: the board `bermuda board` opens "reads the same store as the
// caller". An open board of another store is not that board, so naming it as "the
// board" sends the caller to somebody else's jobs.
func TestRV4BoardOfAnotherStoreIsNotTheCallersBoard(t *testing.T) {
	hc, _ := v4Env(t, "t1", false)
	other := strings.Replace(strings.ReplaceAll(v4BoardUp, "t9", "t4"), `"state":"live",`,
		`"state":"live","argv":["env","BERMUDA_STATE_DIR=/w/other-store","BERMUDA_HERDR=hc","/w/bermuda","board"],`, 1)
	hc.OnRPC("terminal.list", spcTermsReply(other)).Contains("bermuda.anchor")
	out, err := captureStdout(t, v4BoardElsewhere)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "already open in t4") && !strings.Contains(out, "/w/other-store") {
		t.Errorf("stdout %q: t4 shows /w/other-store, not the caller's store", out)
	}
}
