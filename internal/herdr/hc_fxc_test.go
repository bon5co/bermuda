package herdr

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// Fix round 2 C: what the review tests rv17, rv20 and rv21 leave open.

// fcBoardTerm is a terminal labelled as the anchor in which app reports a status;
// "" is one where nothing does.
func fcBoardTerm(addr, state, app string) string {
	m := map[string]any{"address": addr, "state": state, "turn": 0, "cwd": "/work", "status": nil,
		"labels": map[string]string{"bermuda.anchor": "1"}}
	if app != "" {
		m["status"] = map[string]string{"app": app, "state": "idle"}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

// ------------------------------------------------------------------ R29, anchor

// Without an open board there is no anchor: the shell a killed board left behind
// does not count, nor does an agent that was started in it afterwards.
func TestFCAnchorCountsOnlyWhileTheBoardReports(t *testing.T) {
	for name, term := range map[string]string{
		"nothing reports":        fcBoardTerm("t3", "live", ""),
		"an agent reports there": fcBoardTerm("t3", "live", "claude-code"),
		"the terminal has ended": fcBoardTerm("t3", "finished", "bermuda"),
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.list", herdrtest.Result(runList(term)))
			fake.OnCLI("run", herdrtest.Out(runStarted))
			if _, err := h.Launch(context.Background(), runSpec()); err != nil {
				t.Fatalf("Launch: %v", err)
			}
			if line := fake.CLI("run")[0].Line(); strings.Contains(line, "--parent") {
				t.Errorf("parented to a terminal that shows nothing under it: %s", line)
			}
		})
	}
}

// ------------------------------------------------------------------- R34, kinds

func TestFCEveryOtherKindIsItsOwnProgram(t *testing.T) {
	for _, kind := range []string{"claude", "codex", "gemini", "opencode", "cursor-agent", "kiro-cli"} {
		if got := fcProgram(kind); got != kind {
			t.Errorf("kind %s runs %s, want its own name", kind, got)
		}
	}
}

// ------------------------------------------------------------------- R24, start

// fcSilent is t7 as it is before its agent has reported anything.
func fcSilent() herdrtest.Reply { return herdrtest.Result(runTerm("t7", "live", 0, "", nil)) }

// The wait ends with the first status, whichever it is, a blocked one included: hc
// refuses to type into that agent, and says so.
func TestFCAwaitStartEndsWithTheFirstStatus(t *testing.T) {
	for _, status := range []string{"idle", "working", "blocked", "done", "error"} {
		t.Run(status, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.get", fcSilent(), fcSilent(), faLookReply("0 "+status))
			started, err := h.FcAwaitStart(context.Background(), "hc:t7", 10*time.Second)
			if err != nil {
				t.Fatalf("FcAwaitStart: %v", err)
			}
			if started.seen.Status == nil || started.seen.Status.State != status {
				t.Errorf("returned on %+v, want the look that saw %s", started.seen.Status, status)
			}
			if n := len(fake.RPC("terminal.get")); n != 3 {
				t.Errorf("%d looks, want 3", n)
			}
		})
	}
}

// An agent that is up is looked at once for the wait and the prompt together, the
// one look AgentPrompt has always made.
func TestFCPromptGoesOutFromTheLookThatSawTheAgent(t *testing.T) {
	runTestFast(t)
	h, fake := fastHC(t)
	faGets(fake, "4 idle", "5 idle")
	fake.OnCLI("send", faSendReply("true", "idle", 4))
	fake.OnCLI("wait", herdrtest.Out("{}"))
	started, err := h.FcAwaitStart(context.Background(), "hc:t7", 10*time.Second)
	if err != nil {
		t.Fatalf("FcAwaitStart: %v", err)
	}
	status, err := h.FcPromptStarted(context.Background(), started, "go", 10*time.Second)
	if err != nil || status != herdrcli.StatusIdle {
		t.Errorf("FcPromptStarted = %q, %v, want idle at the end of turn 5", status, err)
	}
	if kinds := strings.Join(runKinds(fake), " "); !strings.HasPrefix(kinds, "rpc:terminal.get send ") {
		t.Errorf("asked hc %q, want one look and then the send", kinds)
	}
}

func TestFCAwaitStartGivesUpOnASilentAgent(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", fcSilent())
	start := time.Now()
	_, err := h.FcAwaitStart(context.Background(), "hc:t7", 400*time.Millisecond)
	took := time.Since(start)
	var not *FcNotStarted
	if !errors.As(err, &not) || not.Finished || not.ID != "hc:t7" {
		t.Fatalf("err = %#v, want a FcNotStarted for the live hc:t7", err)
	}
	if took < 400*time.Millisecond || took > 5*time.Second {
		t.Errorf("gave up after %s, want the 400ms it was given", took)
	}
	if n := len(fake.CLI("send")); n != 0 {
		t.Errorf("%d sends into an agent that never reported a status", n)
	}
}

// A terminal that finishes, or goes, ends the wait at once.
func TestFCAwaitStartEndsWithTheTerminal(t *testing.T) {
	for name, tc := range map[string]struct {
		reply herdrtest.Reply
		check func(error) bool
	}{
		"finished": {herdrtest.Result(runTerm("t7", "finished", 0, "", nil)), func(err error) bool {
			var not *FcNotStarted
			return errors.As(err, &not) && not.Finished
		}},
		"gone": {herdrtest.RPCError("not_found", "no terminal t7"), func(err error) bool { return herdrcli.Code(err, CodeAgentGone) }},
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.get", fcSilent(), tc.reply)
			start := time.Now()
			if _, err := h.FcAwaitStart(context.Background(), "hc:t7", time.Minute); !tc.check(err) {
				t.Errorf("err = %#v", err)
			}
			if took := time.Since(start); took > 10*time.Second {
				t.Errorf("held for %s", took)
			}
		})
	}
}

// R19: a look that fails says nothing about the agent, first look or later.
func TestFCAwaitStartLooksAgainAfterAFailedLook(t *testing.T) {
	bad := herdrtest.RPCError("unavailable", "core is restarting")
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", bad, fcSilent(), bad, faLookReply("0 idle"))
	if _, err := h.FcAwaitStart(context.Background(), "hc:t7", 10*time.Second); err != nil {
		t.Errorf("FcAwaitStart: %v", err)
	}

	// When none ever succeeds, the agent is not what gets the blame.
	h2, fake2 := fastHC(t)
	fake2.OnRPC("terminal.get", bad)
	_, err := h2.FcAwaitStart(context.Background(), "hc:t7", 300*time.Millisecond)
	var not *FcNotStarted
	if errors.As(err, &not) || !herdrcli.Code(err, CodePromptStalled) || !strings.Contains(err.Error(), "core is restarting") {
		t.Errorf("err = %v, want nothing typed because of the core", err)
	}
}

func TestFCAwaitStartEndsWithItsContext(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", fcSilent())
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := h.FcAwaitStart(ctx, "hc:t7", time.Minute); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the context's", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("held for %s after its context ended", took)
	}
}

// ---------------------------------------------------------- R30, where it works

// The folder an agent works in is its program's, which moves with cd; the terminal's
// stays the one it was opened in, and counts when hc reports no other.
func TestFCAgentGetReportsWhereTheProgramWorks(t *testing.T) {
	for name, tc := range map[string]struct{ foreground, want string }{
		"moved on":             {`{"name":"claude","cwd":"/home/me/widget"}`, "/home/me/widget"},
		"program without one":  {`{"name":"claude","cwd":""}`, "/work"},
		"no program to ask of": {"null", "/work"},
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnRPC("terminal.get", herdrtest.Result(
				`{"address":"t7","state":"live","turn":1,"cwd":"/work","labels":{},"status":{"app":"claude-code","state":"idle"},"foreground":`+tc.foreground+`}`))
			ag, err := h.AgentGet(context.Background(), "hc:t7")
			if err != nil {
				t.Fatalf("AgentGet: %v", err)
			}
			if ag.CWD != tc.want {
				t.Errorf("cwd %q, want %q", ag.CWD, tc.want)
			}
		})
	}
}
