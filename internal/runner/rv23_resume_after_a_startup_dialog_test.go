package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/flow"
	"github.com/bon5co/bermuda/v3/internal/herdr"
	"github.com/bon5co/bermuda/v3/internal/store"
)

// R24 parks a step whose agent stopped at a start-up dialog, and leaves the terminal open
// so that a person can answer it. The park message then says "resume with: bermuda flow
// resume <run>". A resume launches the step again under the same run id, so under the same
// agent name, and the terminal the person has just made usable still holds that name: hc
// answers name_taken and the step parks no_result, every time, for as long as the terminal
// is open (seen on hc 0.1.23 with claude, terminal t8g).
//
// On the TUI a start that stops at a dialog fails the launch and the tab is reclaimed
// ("The agent never ran, so there is nothing here for a human to attend to"), so there a
// resume starts afresh.
//
// How the resume gets there is left open: prompting the waiting agent, replacing it, or
// starting another one under a new name all pass. The stand-in hc refuses a name a live
// terminal holds, as the real one does, and its agents write result.json as soon as they
// are typed a prompt.
func TestRV23AStepParkedAtAStartUpDialogCanBeResumed(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer func(terminal string) error
	}{
		{"the dialog was answered", func(terminal string) error {
			return os.WriteFile(filepath.Join(terminal, "status"), []byte("idle\n"), 0o600)
		}},
		// The control: with the terminal removed by hand the resume works today.
		{"the terminal was removed", os.RemoveAll},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			runDir := filepath.Join(dir, "run")
			stepDir := StepDir(runDir, "ask")
			terminals := filepath.Join(dir, "t")
			if err := os.MkdirAll(terminals, 0o755); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(dir, "hc")
			if err := os.WriteFile(bin, []byte(`#!/bin/sh
T='`+terminals+`'
v() { read -r x < "$T/$1/$2"; echo "$x"; }
term() {
  st=$(v $1 status); [ "$st" = none ] && st=null || st='{"app":"claude-code","state":"'$st'"}'
  printf '{"address":"%s","name":"%s","state":"%s","turn":%s,"cwd":"/work","status":%s,"labels":{"bermuda.run":"%s","bermuda.agent":"%s"}}' \
    $1 "$(v $1 name)" "$(v $1 life)" "$(v $1 turn)" "$st" "$(v $1 run)" "$(v $1 name)"
}
all=$(ls "$T")
case "$1" in
connect)
  while IFS= read -r line; do
    id=${line#*'"id":'}; id=${id%%,*}
    found=
    for a in $all; do
      case "$line" in *'"'$a'"'*|*'"'$(v $a name)'"'*) found="$found${found:+,}$(term $a)" ;; esac
    done
    case "$line" in
    *'"terminal.list"'*) r='"result":{"terminals":['$found']}' ;;
    *'"terminal.'*) r='"result":'$found
      [ -n "$found" ] || r='"error":{"code":-32000,"message":"no terminal","data":{"kind":"not_found"}}' ;;
    *'"doc.get"'*) r='"result":{"value":null,"version":0}' ;;
    *'"doc.set"'*) r='"result":{"version":1}' ;;
    esac
    printf '{"jsonrpc":"2.0","id":%s,%s}\n' "$id" "$r"
  done ;;
run)
  while [ $# -gt 0 ] && [ "$1" != -- ]; do
    case "$1" in --name) name=$2 ;; bermuda.run=*) run=${1#*=} ;; esac
    shift
  done
  for a in $all; do
    if [ "$(v $a name)" = "$name" ] && [ "$(v $a life)" = live ]; then
      echo '{"error":{"kind":"name_taken","message":"a live terminal is already named \"'$name'\""}}' >&2; exit 1
    fi
  done
  status=idle; a=t6
  [ -e "$T/../asked" ] || { status=none; a=t5; : > "$T/../asked"; } # the first one stops at the dialog
  mkdir "$T/$a"; echo "$name" > "$T/$a/name"; echo "$run" > "$T/$a/run"
  echo live > "$T/$a/life"; echo 0 > "$T/$a/turn"; echo $status > "$T/$a/status"
  echo '{"address":"'$a'"}' ;;
send)
  echo '{"status":"ok","note":"did it"}' > '`+stepDir+`/result.json'
  echo 1 > "$T/$2/turn"
  echo '{"started":true,"status":"idle","turn":0}' ;;
kill) echo finished > "$T/$2/life"; echo '{}' ;;
rm) rm -r "$T/$2"; echo '{}' ;;
*) echo '{}' ;;
esac
`), 0o755); err != nil {
				t.Fatal(err)
			}
			r := &Runner{
				Herdr: &herdr.HC{Bin: bin, AppBin: "/nonexistent/herdr-app", CallTimeout: 5 * time.Second,
					SendRetryEvery: 10 * time.Millisecond, SendRetryFor: 60 * time.Millisecond, SendTotal: time.Second},
				StateDir: dir, ResultPoll: 5 * time.Millisecond, StartTimeout: time.Second,
			}
			w := &Flow{Launch: func(ctx context.Context, job Job, runID, runDir string) (*Run, error) {
				if strings.Contains(runID, flow.OverwatchStepID) {
					return nil, errors.New("no overwatch here") // it only gets to say that the run parks
				}
				return r.ExecuteIn(ctx, job, runID, runDir)
			}}
			def := flow.Flow{ID: "ship", Steps: []store.Step{{ID: "ask", Agent: "do it"}}}
			job := store.Job{ID: "ship", CWD: "/work", Kind: "claude", Model: "sonnet", Timeout: 20 * time.Second}

			first, _ := w.Execute(context.Background(), job, def, "", "20261222T150000Z-ship", runDir)
			if first.Outcome != OutcomeParked || first.ParkReason != ParkBlocked {
				t.Fatalf("first attempt: %q/%q (%s), want it parked blocked at the dialog (R24)", first.Outcome, first.ParkReason, first.Note())
			}
			if err := tc.answer(filepath.Join(terminals, "t5")); err != nil {
				t.Fatal(err)
			}
			again, err := w.Execute(context.Background(), job, def, "", "20261222T150000Z-ship", runDir)
			if err != nil || again.Outcome != OutcomeDone {
				t.Errorf("resumed: %q/%q, want done; err %v", again.Outcome, again.ParkReason, err)
			}
		})
	}
}
