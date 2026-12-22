package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/bon5co/bermuda/v3/internal/flow"
	"github.com/bon5co/bermuda/v3/internal/herdr"
	"github.com/bon5co/bermuda/v3/internal/herdrcli"
	"github.com/bon5co/bermuda/v3/internal/runner"
	"github.com/bon5co/bermuda/v3/internal/store"
)

// The space a flow run works in.
//
// A flow hands one line down its chain — the previous step's published note —
// and that is on purpose: giving B the transcript of A would make the reviewer
// the author in a different costume. But the line is not everything a step
// learned, and until now everything else died with the process. The step that
// discovers the migration already ran cannot tell the step that is about to run
// it again.
//
// So a run opens a space of its own and every step's tab is created in it. A
// thread belongs to a space, and everybody in the space is in the thread without
// joining it, which means the steps get a shared record for free: findings go in
// as they are found, and the next step reads them before it starts. The chain
// still carries the verdict. The thread carries the evidence.
//
// Every failure here is degradation, never refusal. No herdr, no space, a store
// that cannot name a thread — the flow runs exactly as it did before this
// existed, with one line on stderr. A coordination convenience that can stop the
// work is worse than no convenience.

// openFlowSpace resolves the space and thread this attempt's steps share,
// recording both on the run.
//
// A resume reuses the space it recorded, because the steps that already ran
// posted their findings in that thread and a resumed run that opened a fresh one
// would split a single run's record in two with nothing saying so. When the
// recorded space has gone — herdr restarted, somebody closed the window — a new
// one is made and the old thread is named on stderr, so the earlier half is
// still findable.
//
// A space that could not be looked up is not one that has gone (R32). This form is
// for a caller that goes on without a space then; fdFlowSpace is for one that stops.
func openFlowSpace(ctx context.Context, s *store.Store, def flow.Flow, rec *store.Run, cwd string) *runner.FlowSpace {
	space, err := fdFlowSpace(ctx, s, def, rec, cwd)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bermuda:", err)
	}
	return space
}

// fdFlowSpace is openFlowSpace with the one failure a run must not go on after: the
// run has a space of its own on record and nobody can say whether it is still there.
// The run record is not touched then, so the same resume can be given again.
//
// Every other failure stays what it always was, no space and no error.
func fdFlowSpace(ctx context.Context, s *store.Store, def flow.Flow, rec *store.Run, cwd string) (*runner.FlowSpace, error) {
	h := hrdBackend()

	if id := strings.TrimSpace(rec.Space); id != "" {
		ws, err := fdRecordedSpace(ctx, h, id, def.ID)
		if err != nil {
			return nil, fmt.Errorf("run %s was not resumed, because its space %s could not be looked up: %w", rec.ID, id, err)
		}
		if ws != nil {
			label := ws.Label
			if base := runner.LabelBase(label); base != label {
				// The room was renamed when this run parked. It is running
				// again, so the verdict comes off — a space that still says
				// "parked verify" while verify is running is a screen that
				// contradicts itself, and the label is what an operator trusts
				// first.
				if err := h.WorkspaceRename(ctx, ws.WorkspaceID, base); err != nil {
					fmt.Fprintln(os.Stderr, "bermuda: this space still carries its last "+
						"park in its name:", err)
				} else {
					label = base
				}
			}
			space := &runner.FlowSpace{WorkspaceID: ws.WorkspaceID, Label: label,
				Thread: strings.TrimSpace(rec.Thread)}
			if space.Thread == "" {
				space.Thread = ensureSpaceThread(ctx, s, ws.WorkspaceID, ws.Label)
			}
			rec.Thread = space.Thread
			return space, nil
		}
		fmt.Fprintf(os.Stderr, "bermuda: the space this run was using is gone; opening a "+
			"new one. What earlier steps posted is still readable: bermuda thread log "+
			"--thread %s\n", firstNonEmpty(rec.Thread, store.GlobalThread))
	}

	label := runner.SpaceLabel(def.ID)
	ws, root, err := h.WorkspaceCreate(ctx, label, cwd, nil)
	if err != nil || ws == nil {
		fmt.Fprintln(os.Stderr, "bermuda: could not open a space for this flow, so its steps "+
			"share no thread:", err)
		return nil, nil
	}
	// The root tab comes with the workspace whether anybody wants it or not, and
	// nobody does: every step opens its own tab and the park path opens one more.
	// Keeping its id is the whole cost of being able to close it later, and the
	// alternative — leaving it — is a dead shell in every flow room forever.
	space := &runner.FlowSpace{WorkspaceID: ws.WorkspaceID, Label: firstNonEmpty(ws.Label, label)}
	if root != nil {
		space.RootTabID = strings.TrimSpace(root.TabID)
	}
	space.Thread = ensureSpaceThread(ctx, s, space.WorkspaceID, space.Label)
	rec.Space, rec.Thread = space.WorkspaceID, space.Thread
	return space, nil
}

// How long a space of the hc backend is asked after when hc does not answer, and
// how often: long enough for a core that is restarting. Variables so a test does
// not have to wait it out.
var (
	fdLookFor   = 5 * time.Second
	fdLookEvery = 500 * time.Millisecond
)

// fdRecordedSpace looks up the space a run recorded. nil without an error means it
// has gone and a new one may be opened.
//
// For a space of the hc backend only the "no such workspace" answer means that
// (R32), and so does an entry that is not this flow's (R26). Anything else is a core
// that did not answer: it is asked again for a moment, at least once however long the
// first look took (R37), and then it is the caller's error. Taking it for "gone" would open a second space and forget the first, which
// has no window anybody could find it by.
//
// On the herdr TUI any failure counts as gone, as it always has (S1.6).
func fdRecordedSpace(ctx context.Context, h herdr.Backend, id, flowID string) (*herdrcli.Workspace, error) {
	if !herdr.IsHCID(id) {
		ws, err := h.WorkspaceGet(ctx, id)
		if err != nil {
			return nil, nil
		}
		return ws, nil
	}
	start := time.Now()
	for made := 1; ; made++ {
		ws, err := h.WorkspaceGet(ctx, id)
		switch {
		case err == nil && ws != nil && fdIsFlowSpace(ws.Label, flowID):
			return ws, nil
		case err == nil, herdrcli.Code(err, herdr.CodeWorkspaceGone):
			return nil, nil
		case made > 1 && time.Since(start)+fdLookEvery > fdLookFor:
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, err
		case <-time.After(fdLookEvery):
		}
	}
}

// fdIsFlowSpace reports whether a label is one runner.SpaceLabel gave a run of this
// flow, with or without the verdict a park puts behind it (R26). The id alone does
// not say so: the herdr TUI hands ids out again after a restart, so the one on an
// old row may by now be a window a person opened.
func fdIsFlowSpace(label, flowID string) bool {
	if flowID = strings.TrimSpace(flowID); flowID == "" {
		flowID = "flow"
	}
	random, ok := strings.CutPrefix(runner.LabelBase(label), "FLOWS:"+flowID+":")
	return ok && random != "" && !strings.Contains(random, ":")
}

// ensureSpaceThread names the space's thread, or returns empty having said why.
//
// Empty is a usable answer: the steps still share the space, they just have
// nowhere to write. Failing the flow over it would trade the work for the
// record-keeping.
func ensureSpaceThread(ctx context.Context, s *store.Store, workspaceID, label string) string {
	t, err := s.EnsureWorkspaceThread(ctx, workspaceID, label)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bermuda: this flow's space has no thread:", err)
		return ""
	}
	return t.ID
}

// briefFlowSpace opens the thread with what this run is, so the first step reads
// a briefing rather than an empty conversation.
//
// It also means the thread stands on its own afterwards. Read back a week later
// it says which flow ran, what it was called with, and what the steps were —
// none of which is recoverable from a wall of findings.
func briefFlowSpace(ctx context.Context, s *store.Store, space *runner.FlowSpace, def flow.Flow, rec store.Run, resumed bool) {
	if !space.HasThread() {
		return
	}
	verb := "flow"
	if resumed {
		verb = "resuming flow"
	}
	body := fmt.Sprintf("%s %s, run %s: %s", verb, def.ID, rec.ID, stepLine(def))
	if in := strings.TrimSpace(rec.Input); in != "" {
		body += fmt.Sprintf("\ncalled with: %s", in)
	}
	postToFlowThread(ctx, s, space, def, rec, body)
}

// closeFlowSpace retires the space when the flow finished, and leaves it alone
// when it did not.
//
// The rule is the one runs already follow for tabs: a clean finish reclaims what
// it opened, and anything parked stays on screen because a human has to look at
// it. Closing is not deleting — `bermuda thread log --thread <id>` reads every
// word of a closed thread — so what the steps found outlives the window they
// found it in.
func closeFlowSpace(ctx context.Context, s *store.Store, space *runner.FlowSpace, def flow.Flow, rec store.Run, wr *runner.FlowRun) {
	if !space.Usable() {
		return
	}
	if wr == nil || wr.Outcome != runner.OutcomeDone {
		parkFlowSpace(ctx, s, space, def, rec, wr)
		return
	}
	if space.HasThread() {
		postToFlowThread(ctx, s, space, def, rec, fmt.Sprintf("flow %s finished: %s", def.ID, wr.Note()))
		fbRetireThread(ctx, s, space)
	}
	if err := fdCloseSpace(ctx, hrdBackend(), space.WorkspaceID); err != nil {
		fmt.Fprintln(os.Stderr, "bermuda: this flow's space is finished with but still open:", err)
	}
}

// fdCloseSpace closes a space for a flow run that is ending. When the run was
// resumed from a terminal in that very space, the terminal is left to
// fdEndOwnTerminal: closing it here would cut the run off before it had printed how
// it went (R33).
func fdCloseSpace(ctx context.Context, h interface {
	WorkspaceClose(ctx context.Context, workspaceID string) error
}, id string) error {
	hc, ok := h.(*herdr.HC)
	if !ok {
		return h.WorkspaceClose(ctx, id)
	}
	own, err := hc.FdCloseSpace(ctx, id, nil)
	fdEndOwnTerminal(ctx, hc, own)
	return err
}

// fdEndScript ends terminals and removes them, from outside: $1 is hc, $2 the
// terminals' addresses, $3 the bermuda that asked. It lets that bermuda finish (for up to 10 s)
// and leaves its last line on the screen for a moment. The kill is repeated with the
// removal because a core that is restarting refuses both, and ending a terminal that
// has already ended does nothing.
const fdEndScript = `n=0
while [ $n -lt 100 ] && kill -0 "$3" 2>/dev/null; do n=$((n+1)); sleep 0.1; done
sleep 0.5
left=0
for t in $2; do
  n=0
  until "$1" kill "$t"; "$1" rm "$t"; do
    n=$((n+1))
    [ $n -lt 20 ] || { left=1; break; }
    sleep 0.5
  done
done
exit $left`

// fdStart starts a process nobody waits for. A variable so a test can look at what
// would be started without leaving it running behind the test.
var fdStart = func(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// fdEndOwnTerminal ends and removes the terminals this process runs in, as
// FdCloseSpace names them, "" for none (R33, R36). Ending one ends this process, so neither can be done from here: both are
// left to a process in a session of its own, which the hangup does not reach. It is
// called last, when everything a person has to be told has been printed.
//
// own comes from FdCloseSpace, which has checked that bermuda started the terminal
// (S3.10). Where no such process can be started they are ended from here, and what
// stays behind is a finished record.
func fdEndOwnTerminal(ctx context.Context, hc *herdr.HC, own string) {
	if own == "" {
		return
	}
	ids := strings.Fields(own)
	addrs := make([]string, len(ids))
	for i, id := range ids {
		addrs[i] = herdr.TrimHCID(id)
	}
	cmd := exec.Command("/bin/sh", "-c", fdEndScript, "bermuda-close",
		hc.Bin, strings.Join(addrs, " "), strconv.Itoa(os.Getpid()))
	cmd.SysProcAttr = detachSysProcAttr()
	if fdStart(cmd) == nil {
		return
	}
	for _, id := range ids {
		if err := hc.KillOwned(ctx, id); err != nil {
			fmt.Fprintf(os.Stderr, "bermuda: this terminal (%s) is still open: %v\n", id, err)
		}
	}
}

// fbRetireThread closes the thread of a space that is going away, whether its flow
// finished or a person closed a parked one.
//
// Closed here rather than left to the daemon's sweep, so a machine running no
// daemon does not accumulate open threads for spaces that have gone. A refusal —
// something still holds a lease taken from this thread — is not an error worth
// failing a finished run over, and the sweep will get it once the resource comes
// back.
func fbRetireThread(ctx context.Context, s *store.Store, space *runner.FlowSpace) {
	if !space.HasThread() {
		return
	}
	if err := s.CloseThread(ctx, space.Thread, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, "bermuda: leaving this flow's thread open:", err)
	}
}

// fbCloseRunSpace is "bermuda flow close" for a run that is not running (R15).
//
// A space that has already gone is success, said as such: the command is an
// acknowledgement, and giving it twice, or after somebody closed the window, is
// not a mistake anybody has to deal with. A space of the other backend is
// refused, because asking this one about it would be answered "no such space" and
// read as closed when it is not (S1.5).
//
// Only a space that is still this run's is closed (R26). One that now carries
// another label, or that another run is working in, is somebody else's under an id
// that was handed out again: this run's own has gone, which is what is said, and
// nothing is touched. Not being able to look is an error, never a reason to close.
//
// The thread goes only once the space has. A finished flow retires its thread
// either way, but this run can still be resumed: were the space to stay and the
// thread not, the steps still to come would have nowhere to write.
//
// Typed in a terminal of the space itself, the command ends that terminal after
// everything else, its own message included (R33).
func fbCloseRunSpace(ctx context.Context, s *store.Store, h herdr.Backend, rec store.Run, out io.Writer) error {
	id := strings.TrimSpace(rec.Space)
	if id == "" {
		fmt.Fprintf(out, "run %s opened no space; there is nothing to close\n", rec.ID)
		return nil
	}
	if err := feOtherBackend(h, rec, "close"); err != nil {
		return err
	}
	other, err := fdRunningIn(ctx, s, id, rec.ID)
	if err != nil {
		return fmt.Errorf("close the space of run %s: %w", rec.ID, err)
	}
	taken := other != ""
	mine := func(label string) bool {
		taken = taken || !fdIsFlowSpace(label, rec.Flow)
		return !taken
	}
	own := ""
	hc, onHC := h.(*herdr.HC)
	switch {
	case taken:
	case onHC:
		own, err = hc.FdCloseSpace(ctx, id, mine)
	default:
		var ws *herdrcli.Workspace
		if ws, err = h.WorkspaceGet(ctx, id); err == nil && ws != nil && mine(ws.Label) {
			err = h.WorkspaceClose(ctx, id)
		}
	}
	gone := taken || herdrcli.Code(err, herdr.CodeWorkspaceGone)
	if err != nil && !gone {
		return fmt.Errorf("close the space of run %s: %w", rec.ID, err)
	}
	if !taken {
		fbRetireThread(ctx, s, &runner.FlowSpace{WorkspaceID: id, Thread: strings.TrimSpace(rec.Thread)})
	}
	if gone {
		fmt.Fprintf(out, "the space of run %s is already closed\n", rec.ID)
	} else {
		fmt.Fprintf(out, "closed the space of run %s\n", rec.ID)
	}
	fdEndOwnTerminal(ctx, hc, own)
	return nil
}

// fdRunningIn names a run other than this one that is working in a space, "" when
// there is none. Two runs of one flow give their spaces labels of the same shape, so
// on the herdr TUI, where an id can come round again, the label alone does not tell
// an old run's space from the one a newer run is using.
func fdRunningIn(ctx context.Context, s *store.Store, space, runID string) (string, error) {
	runs, err := s.Runs(ctx, store.StepRunning, 200)
	if err != nil {
		return "", err
	}
	for _, r := range runs {
		if r.ID != runID && strings.TrimSpace(r.Space) == space {
			return r.ID, nil
		}
	}
	return "", nil
}

// feOtherBackend refuses a flow verb for a run whose space the other backend handed out
// (S1.5, R38), and names the command that would work. nil when the run has no space, or
// one of this backend, or no backend answered at all, which the caller finds out itself.
func feOtherBackend(h herdr.Backend, rec store.Run, verb string) error {
	id := strings.TrimSpace(rec.Space)
	owner := fbBackendOf(id)
	if id == "" || h.Name() == owner || (h.Name() != herdr.NameHC && h.Name() != herdr.NameTUI) {
		return nil
	}
	return fmt.Errorf("the space of run %s (%s) belongs to the %s backend and this process is on %s: "+
		"BERMUDA_HERDR=%s bermuda flow %s %s", rec.ID, id, owner, h.Name(), owner, verb, rec.ID)
}

// fbBackendOf names the backend that handed out an id (S1.5).
func fbBackendOf(id string) string {
	if herdr.IsHCID(id) {
		return herdr.NameHC
	}
	return herdr.NameTUI
}

// spaceKeeper is the part of herdr the park path uses.
//
// An interface rather than the client itself so a test can watch what a park
// does to a room without a live herdr: the whole point of this path is which
// calls it makes, and a test that made them for real would rename and open tabs
// in whatever window the machine running the suite happens to have.
type spaceKeeper interface {
	PaneList(ctx context.Context, workspaceID string) ([]herdrcli.Pane, error)
	TabCreate(ctx context.Context, workspaceID, label, cwd string, env map[string]string) (*herdrcli.Pane, error)
	TabClose(ctx context.Context, tabID string) error
	WorkspaceRename(ctx context.Context, workspaceID, label string) error
	WorkspaceClose(ctx context.Context, workspaceID string) error
}

// keeper returns the herdr client, or nil when there is none. A variable so a
// test can substitute one.
var keeper = func() spaceKeeper { return hrdBackend() }

// parkFlowSpace leaves the room in a state an operator can act on.
//
// A parked run keeps its space, because a human has to look at it. That was
// half the mechanism: the space stayed open and nothing in it said why, so a
// flow of `run:` steps left an open room with a blank shell in it and the
// verdict only in the database. The record is written where somebody standing
// in the room can read it — the thread gets the ending, the label gets the
// verdict, and one tab lands on the artifacts.
//
// The space is not closed here unless the flow sets close_on_park: closing it is how the
// operator acknowledges the run, which is a thing only they can do. Herdr
// refuses to close the last tab in a workspace, so the room outlives every tab
// in it and the ack is unambiguous.
func parkFlowSpace(ctx context.Context, s *store.Store, space *runner.FlowSpace,
	def flow.Flow, rec store.Run, wr *runner.FlowRun) {

	note, stoppedAt, reason := "the run did not finish", "", runner.ParkReason("")
	if wr != nil {
		note, stoppedAt, reason = wr.Note(), wr.StoppedAt, wr.ParkReason
	}
	if space.HasThread() {
		// The ending, in the conversation that holds everything else about this
		// run. A thread that stops mid-sentence is the shape a reader has to
		// leave to interpret; the resume command is here because this is where
		// somebody is when they want it.
		//
		// The thread stays open, unlike a finished run's: a resume writes into
		// it, and closing it now would split one run's record at its least
		// useful moment.
		postToFlowThread(ctx, s, space, def, rec,
			fmt.Sprintf("flow %s parked: %s — resume with: bermuda flow resume %s",
				def.ID, note, rec.ID))
	}

	h := keeper()
	if h == nil {
		return
	}
	if def.CloseOnPark {
		// The flow asked not to keep the room: its parks are read from the thread
		// and the run record, and a resume opens a fresh space when this one is gone.
		if err := fdCloseSpace(ctx, h, space.WorkspaceID); err != nil {
			fmt.Fprintln(os.Stderr, "bermuda: this flow closes its space on park, but it is still open:", err)
			return
		}
		fmt.Fprintf(os.Stderr, "bermuda: this run parked; its space is closed (close_on_park).\n  bermuda flow status %s\n", rec.ID)
		return
	}
	if label := strings.TrimSpace(space.Label); label != "" {
		if err := h.WorkspaceRename(ctx, space.WorkspaceID,
			runner.LabelParked(label, stoppedAt, reason)); err != nil {
			fmt.Fprintln(os.Stderr, "bermuda: this space keeps its running name:", err)
		}
	}
	// A tab sitting on the run directory, named for the verdict. An agent step
	// that failed already left its own tab and that is the better thing to read;
	// this is for the case there is none — a `run:` step has no agent and no
	// pane, so without it the room is a blank shell. It costs one tab in the
	// case where both exist, which is cheaper than the case where neither does.
	//
	// One per room, not one per park: a run that is resumed and parks again is
	// the ordinary case for a flow that needs a human, and a tab per attempt
	// turns the room an operator opened for the verdict into a pile of
	// identical shells. The one already sitting in the run directory is that
	// tab — no step's tab is there, because a step runs in the job's working
	// directory.
	if dir := strings.TrimSpace(rec.RunDir); dir != "" && !hasPaneIn(ctx, h, space.WorkspaceID, dir) {
		env := map[string]string{"BERMUDA_RUN_ID": rec.ID, "BERMUDA_RUN_DIR": dir}
		if space.HasThread() {
			env[runner.EnvThread] = space.Thread
		}
		if _, err := h.TabCreate(ctx, space.WorkspaceID, parkedTabLabel(stoppedAt, reason), dir, env); err != nil {
			fmt.Fprintln(os.Stderr, "bermuda: no tab for this run's evidence:", err)
		}
	}
	reapRootTab(ctx, h, space)
	if herdr.IsVirtualSpaceID(space.WorkspaceID) {
		// No window shows this space, so there is nothing to close by hand (R15).
		fmt.Fprintf(os.Stderr, "bermuda: this run parked and its space is still open — "+
			"acknowledge it with: bermuda flow close %s\n  bermuda flow status %s\n", rec.ID, rec.ID)
	} else {
		fmt.Fprintf(os.Stderr, "bermuda: this run parked and its space is still open — "+
			"close the space to acknowledge it.\n  bermuda flow status %s\n", rec.ID)
	}
	if space.HasThread() {
		fmt.Fprintf(os.Stderr, "  bermuda thread log --thread %s\n", space.Thread)
	}
}

// reapRootTab closes the empty tab herdr made along with the workspace, now that
// the room holds one somebody will actually read.
//
// It runs at park because that is the moment the room stops being a workspace a
// run is using and becomes a screen an operator opens: the label carries the
// verdict, one tab sits on the artifacts, and the shell that has been empty
// since the space was created is the only thing left that means nothing. A run
// that finishes never gets here — closeFlowSpace takes the whole workspace.
//
// The check that some other tab exists is explicit rather than delegated to
// herdr's own refusal to close the last tab in a workspace. Both end with the
// room intact, but leaning on the refusal turns the ordinary case — a `run:`
// step that parked before anything opened a second tab — into an error line
// about a failed close, which trains a reader to ignore the one line that would
// matter if the close failed for a real reason.
//
// A herdr that cannot list panes is treated as "do not touch it": the cost of
// that guess is the spare tab we already have, and the cost of the other guess
// is an empty room.
func reapRootTab(ctx context.Context, h spaceKeeper, space *runner.FlowSpace) {
	root := strings.TrimSpace(space.RootTabID)
	if root == "" {
		// Either herdr never told us which tab it made, or this is a resumed run
		// whose root tab the first attempt already reaped.
		return
	}
	panes, err := h.PaneList(ctx, space.WorkspaceID)
	if err != nil {
		return
	}
	occupied := false
	for _, p := range panes {
		if strings.TrimSpace(p.TabID) != root {
			occupied = true
			break
		}
	}
	if !occupied {
		return
	}
	if err := h.TabClose(ctx, root); err != nil {
		fmt.Fprintln(os.Stderr, "bermuda: this space keeps the empty tab it was opened with:", err)
		return
	}
	// One reap per space: saying it is gone stops a second park from asking herdr
	// to close a tab that no longer exists.
	space.RootTabID = ""
}

// hasPaneIn reports whether the space already holds a shell sitting in this
// directory.
//
// A herdr that cannot answer is treated as "no": the cost of the wrong guess is
// one spare tab, and the cost of the other wrong guess is a parked run with
// nothing in its room.
func hasPaneIn(ctx context.Context, h spaceKeeper, workspaceID, dir string) bool {
	panes, err := h.PaneList(ctx, workspaceID)
	if err != nil {
		return false
	}
	for _, p := range panes {
		if p.CWD == dir {
			return true
		}
	}
	return false
}

// parkedTabLabel names the tab an operator lands in.
func parkedTabLabel(stoppedAt string, reason runner.ParkReason) string {
	label := "parked"
	if stoppedAt != "" {
		label += ": " + stoppedAt
	}
	if reason != "" {
		label += " (" + string(reason) + ")"
	}
	return label
}

// postToFlowThread writes one line into the flow's thread as the run itself.
//
// The author is the run, not a step: these are the harness's own messages, and
// attributing them to whichever step happened to be next would read as that
// agent having said something it did not.
func postToFlowThread(ctx context.Context, s *store.Store, space *runner.FlowSpace, def flow.Flow, rec store.Run, body string) {
	_, err := s.ThreadPost(ctx, store.ThreadMessage{
		Thread: space.Thread,
		Kind:   store.KindNote,
		By:     store.Identity{Name: firstNonEmpty(def.ID, rec.JobID, "flow"), JobID: rec.JobID, RunID: rec.ID},
		Body:   body,
	})
	if err != nil {
		// The flow is what matters; a missing opening note costs a reader context
		// and costs the run nothing.
		fmt.Fprintln(os.Stderr, "bermuda: could not write to this flow's thread:", err)
	}
}

// stepLine names the steps in order, for the opening note.
func stepLine(def flow.Flow) string {
	ids := make([]string, 0, len(def.Steps))
	for _, st := range def.Steps {
		ids = append(ids, st.ID)
	}
	return fmt.Sprintf("%d steps — %s", len(ids), strings.Join(ids, " then "))
}
