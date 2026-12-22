package herdr

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v3/internal/herdr/herdrtest"
	"github.com/bon5co/bermuda/v3/internal/herdrcli"
)

// Fix round A: what the review tests rv2 to rv8 leave open. The answers of hc used
// here are the ones measured on hc 0.1.23: a send answers with the turn and status
// as they were when the text went in, and the turn number goes up when a turn ends.

// faFast is runTestFast with a start window of test scale.
func faFast(t *testing.T, window time.Duration) {
	t.Helper()
	runTestFast(t)
	old := faStartWindow
	faStartWindow = window
	t.Cleanup(func() { faStartWindow = old })
}

// faGets scripts terminal.get for t7 as "turn status" words, the last repeating.
func faGets(f *herdrtest.Fake, looks ...string) {
	var replies []herdrtest.Reply
	for _, l := range looks {
		replies = append(replies, faLookReply(l))
	}
	f.OnRPC("terminal.get", replies...)
}

func faLookReply(look string) herdrtest.Reply {
	var turn int
	var status string
	if _, err := fmt.Sscanf(look, "%d %s", &turn, &status); err != nil {
		panic(look + ": " + err.Error())
	}
	return herdrtest.Result(runTerm("t7", "live", turn, status, nil))
}

func faSendReply(started, status string, turn int) herdrtest.Reply {
	return herdrtest.Out(fmt.Sprintf(`{"started":%s,"status":"%s","turn":%d}`, started, status, turn))
}

// ------------------------------------------------------------------ R13, sender

// faSenders wraps the fake hc so that every send records whose it was: one line
// "<HC_TERMINAL_ID>|<text>" each.
func faSenders(t *testing.T, h *HC) func() []string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "senders")
	wrapper := filepath.Join(t.TempDir(), "hc")
	script := fmt.Sprintf(`#!/bin/sh
if [ "$1" = send ]; then
  for text in "$@"; do :; done
  printf '%%s|%%s\n' "${HC_TERMINAL_ID-unset}" "$text" >> '%s'
fi
exec '%s' "$@"
`, log, h.Bin)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h.Bin = wrapper
	return func() []string {
		b, _ := os.ReadFile(log)
		return strings.Split(strings.TrimSpace(string(b)), "\n")
	}
}

// R13: everything the runner types goes out without the caller's identity, the
// retries of a refused send included; a thread message keeps it.
func TestFAPromptsAreAnonymousAndThreadMessagesAreNot(t *testing.T) {
	faFast(t, 100*time.Millisecond)
	t.Setenv("HC_TERMINAL_ID", "t1")
	h, fake := fastHC(t)
	h.SendRetryFor, h.SendTotal = 5*time.Second, 10*time.Second
	senders := faSenders(t, h)
	faGets(fake, "0 idle", "1 idle")
	fake.OnCLI("send", herdrtest.Replies(
		herdrtest.CLIError("unavailable", "still starting"), faSendReply("true", "idle", 0))...)
	if _, err := h.AgentPrompt(context.Background(), "hc:t7", "/clear", 5*time.Second); err != nil {
		t.Fatalf("AgentPrompt: %v", err)
	}
	if err := h.AgentNotify(context.Background(), "hc:t7", "[thread g] ada: hi"); err != nil {
		t.Fatalf("AgentNotify: %v", err)
	}
	want := "unset|/clear,unset|/clear,t1|[thread g] ada: hi"
	if got := strings.Join(senders(), ","); got != want {
		t.Errorf("sends went out as\n  %s\nwant\n  %s", got, want)
	}
}

// Only the sender is dropped: hc still needs the rest (its socket, PATH, HOME).
func TestFAAnonymousEnvironmentDropsOnlyTheSender(t *testing.T) {
	t.Setenv("HC_TERMINAL_ID", "t1")
	t.Setenv("HC_TERMINAL_ID_NOT", "kept")
	t.Setenv("HC_TERMINAL_SOCKET", "/s")
	env := strings.Join(faAnonymousEnv(), "\n") + "\n"
	if strings.Contains(env, "HC_TERMINAL_ID=") {
		t.Error("HC_TERMINAL_ID is still there")
	}
	for _, want := range []string{"HC_TERMINAL_ID_NOT=kept\n", "HC_TERMINAL_SOCKET=/s\n", "PATH="} {
		if !strings.Contains(env, want) {
			t.Errorf("the environment lost %q", want)
		}
	}
	if n, all := len(faAnonymousEnv()), len(os.Environ()); n != all-1 {
		t.Errorf("%d of %d variables left, want all but one", n, all)
	}
}

// --------------------------------------------------------------- R20, deadline

// R20: a prompt gets its own, longer deadline; a thread message is still cut at the
// call deadline.
func TestFASlowSendIsCutForAThreadMessageAndNotForAPrompt(t *testing.T) {
	faFast(t, 100*time.Millisecond)
	h, fake := fastHC(t)
	h.CallTimeout, h.SendTotal = 300*time.Millisecond, 300*time.Millisecond
	faGets(fake, "0 idle", "1 idle")
	fake.OnCLI("send", faSendReply("true", "idle", 0).After(time.Second))
	status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 5*time.Second)
	if err != nil || status != herdrcli.StatusIdle {
		t.Errorf("AgentPrompt = %q, %v; a send of 1s was cut at the 300ms meant for other calls", status, err)
	}
	if err := h.AgentNotify(context.Background(), "hc:t7", "hi"); err == nil {
		t.Error("a thread message was given longer than its own cap")
	}
	if d := (&HC{}).faSendDeadline(); d != 60*time.Second {
		t.Errorf("default deadline of a prompt's send = %s, want 60s", d)
	}
}

// The deadline is each attempt's: one that starts at the end of the retry window
// is not cut to what is left of a shared total.
func TestFALastRetryOfAPromptGetsTheWholeDeadline(t *testing.T) {
	faFast(t, 100*time.Millisecond)
	h, fake := fastHC(t)
	h.SendRetryEvery, h.SendRetryFor, h.FaSendDeadline = 300*time.Millisecond, 5*time.Second, 5*time.Second
	h.SendTotal = 400 * time.Millisecond // S2.7's cap, for thread messages
	faGets(fake, "0 idle", "1 idle")
	fake.OnCLI("send", herdrtest.Replies(
		herdrtest.Repeat(herdrtest.CLIError("unavailable", "still starting"), 2),
		faSendReply("true", "idle", 0).After(time.Second))...)
	if _, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 5*time.Second); err != nil {
		t.Errorf("AgentPrompt: %v", err)
	}
	if n := len(fake.CLI("send")); n != 3 {
		t.Errorf("%d sends, want two refusals and the slow one", n)
	}
}

// ------------------------------------------------------------ R19, started:false

// started:false starts a window, and any sign of the turn inside it ends it.
func TestFANotStartedYetIsNotAStall(t *testing.T) {
	for name, looks := range map[string][]string{
		"goes to work late":       {"3 idle", "3 idle", "3 idle", "3 working", "4 idle"},
		"a turn too short to see": {"3 idle", "3 idle", "3 idle", "4 idle"},
	} {
		t.Run(name, func(t *testing.T) {
			faFast(t, 5*time.Second)
			h, fake := fastHC(t)
			faGets(fake, looks...)
			fake.OnCLI("send", faSendReply("false", "idle", 3))
			fake.OnCLI("wait", herdrtest.Out("{}"))
			status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 0)
			if err != nil || status != herdrcli.StatusIdle {
				t.Errorf("AgentPrompt = %q, %v, want idle at the end of turn 4", status, err)
			}
		})
	}
}

// An agent that goes from idle straight to a question ends no turn (measured), so
// it has to settle on the status alone, or a job with no timeout waits for ever.
func TestFABlockedWithoutATurnSettles(t *testing.T) {
	faFast(t, 5*time.Second)
	h, fake := fastHC(t)
	faGets(fake, "0 idle", "0 blocked")
	fake.OnCLI("send", faSendReply("false", "idle", 0))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	status, err := h.AgentPrompt(ctx, "hc:t7", "go", 0)
	if err != nil || status != herdrcli.StatusBlocked {
		t.Errorf("AgentPrompt = %q, %v, want blocked at once", status, err)
	}
}

// Without a deadline the window alone ends a swallowed prompt. started:null is a
// program that reports no status, and no stall: it is waited for.
func TestFASwallowedPromptWithNoDeadlineAndNullStarted(t *testing.T) {
	faFast(t, 200*time.Millisecond)
	h, fake := fastHC(t)
	faGets(fake, "0 idle")
	fake.OnCLI("send", faSendReply("false", "idle", 0))
	fake.OnCLI("wait", herdrtest.Out("{}"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	if _, err := h.AgentPrompt(ctx, "hc:t7", "go", 0); !herdrcli.Code(err, CodePromptStalled) {
		t.Errorf("err = %v after %s, want agent_prompt_stalled", err, time.Since(start))
	}
	if took := time.Since(start); took < 200*time.Millisecond {
		t.Errorf("stalled after %s, before the window was over", took)
	}

	fake.OnCLI("send", herdrtest.Out(`{"started":null,"status":null,"turn":0}`))
	if _, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 600*time.Millisecond); !herdrcli.Code(err, CodeTimeout) {
		t.Errorf("started:null: err = %v, want the timeout class: nobody can tell whether it started", err)
	}
}

func faStalledPrompt(t *testing.T) (*HC, *herdrtest.Fake, error) {
	t.Helper()
	faFast(t, 50*time.Millisecond)
	h, fake := fastHC(t)
	faGets(fake, "3 idle")
	fake.OnCLI("send", faSendReply("false", "idle", 3))
	fake.OnCLI("wait", herdrtest.Out("{}"))
	_, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 0)
	if !herdrcli.Code(err, CodePromptStalled) {
		t.Fatalf("err = %v, want a stall to resume from", err)
	}
	return h, fake, err
}

// Before a resend: an agent that began after all is waited for, whatever stage its
// turn is at; one that did not is a stall still, at once.
func TestFAPromptResumeFollowsATurnThatBeganAfterTheStall(t *testing.T) {
	for name, tc := range map[string]struct {
		looks []string
		want  herdrcli.AgentStatus
	}{
		"at work":             {[]string{"3 working", "4 done"}, herdrcli.StatusDone},
		"been and gone":       {[]string{"4 idle"}, herdrcli.StatusIdle},
		"asking a question":   {[]string{"3 blocked"}, herdrcli.StatusBlocked},
		"one look that fails": {[]string{"4 idle"}, herdrcli.StatusIdle},
	} {
		t.Run(name, func(t *testing.T) {
			h, fake, stall := faStalledPrompt(t)
			var replies []herdrtest.Reply
			if strings.Contains(name, "fails") {
				replies = append(replies, herdrtest.RPCError("unavailable", "core is restarting"))
			}
			for _, l := range tc.looks {
				replies = append(replies, faLookReply(l))
			}
			fake.OnRPC("terminal.get", replies...)
			status, err := h.FaPromptResume(context.Background(), "hc:t7", stall, 5*time.Second)
			if err != nil || status != tc.want {
				t.Errorf("FaPromptResume = %q, %v, want %q", status, err, tc.want)
			}
		})
	}
	t.Run("not begun", func(t *testing.T) {
		h, _, stall := faStalledPrompt(t)
		faStartWindow = time.Hour // it has had its window
		start := time.Now()
		if _, err := h.FaPromptResume(context.Background(), "hc:t7", stall, 0); !herdrcli.Code(err, CodePromptStalled) {
			t.Errorf("err = %v, want the stall again", err)
		}
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("took %s to say so", took)
		}
	})
	t.Run("never typed", func(t *testing.T) {
		h, fake := fastHC(t)
		faGets(fake, "3 working")
		fake.OnCLI("send", herdrtest.CLIError("unavailable", "still starting"))
		_, stall := h.AgentPrompt(context.Background(), "hc:t7", "go", 0)
		before := len(fake.Calls())
		if _, err := h.FaPromptResume(context.Background(), "hc:t7", stall, 0); !herdrcli.Code(err, CodePromptStalled) {
			t.Errorf("err = %v: work the agent is doing cannot be the prompt it was never given", err)
		}
		if n := len(fake.Calls()) - before; n != 0 {
			t.Errorf("asked hc %d things about a prompt that was never typed", n)
		}
	})
}

// ------------------------------------------------------------------- H3, turns

// An earlier turn that ends between the look before the send and the text going in
// is not the prompt's, however slow the agent is to begin on it.
func TestFATurnThatEndedWhileThePromptWasSentIsNotOurs(t *testing.T) {
	faFast(t, 5*time.Second)
	h, fake := fastHC(t)
	faGets(fake, "10 working", "11 done", "11 done", "11 working", "12 idle")
	fake.OnCLI("send", faSendReply("false", "done", 11)) // the text went in after turn 11 had ended
	fake.OnCLI("wait", herdrtest.Out("{}"))
	status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 10*time.Second)
	if err != nil || status != herdrcli.StatusIdle {
		t.Errorf("AgentPrompt = %q, %v, want idle at turn 12: turn 11 was the earlier work", status, err)
	}
}

// A prompt typed into an agent at work: the next turn to end is the earlier one's.
// Measured with a program that rests between the two: turn 8 working, 9 done, 9
// working, 10 done.
func TestFAPromptBehindARunningTurnWaitsForItsOwn(t *testing.T) {
	for name, looks := range map[string][]string{
		"rests in between":       {"8 working", "8 working", "9 done", "9 done", "9 working", "10 idle"},
		"goes straight on":       {"8 working", "8 working", "9 working", "10 idle"},
		"own turn not seen":      {"8 working", "8 working", "9 done", "10 idle"},
		"rest seen as no status": {"8 working", "9 pondering", "9 done", "9 working", "10 idle"},
	} {
		t.Run(name, func(t *testing.T) {
			faFast(t, 5*time.Second)
			h, fake := fastHC(t)
			faGets(fake, looks...)
			fake.OnCLI("send", faSendReply("true", "working", 8))
			fake.OnCLI("wait", herdrtest.Out("{}"))
			status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 10*time.Second)
			if err != nil || status != herdrcli.StatusIdle {
				t.Errorf("AgentPrompt = %q, %v, want idle at turn 10: turn 9 was the earlier work", status, err)
			}
		})
	}
}

// claude takes a prompt typed while it works into the turn it is on (measured: one
// turn for both), so no second turn comes: the window ends the wait, or the
// deadline when it is sooner, and it is settled, not timed out.
func TestFAPromptTakenIntoTheRunningTurnSettlesAfterTheWindow(t *testing.T) {
	for name, timeout := range map[string]time.Duration{"window": 0, "deadline first": 400 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			window := 300 * time.Millisecond
			if timeout > 0 {
				window = time.Hour
			}
			faFast(t, window)
			h, fake := fastHC(t)
			faGets(fake, "8 working", "9 done")
			fake.OnCLI("send", faSendReply("true", "working", 8))
			fake.OnCLI("wait", herdrtest.Out("{}"))
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			start := time.Now()
			status, err := h.AgentPrompt(ctx, "hc:t7", "go", timeout)
			if err != nil || status != herdrcli.StatusDone {
				t.Errorf("AgentPrompt = %q, %v, want done", status, err)
			}
			if took := time.Since(start); took < 300*time.Millisecond {
				t.Errorf("settled after %s: a second turn had no chance to begin", took)
			}
		})
	}
}

// Blocked needs a person whichever turn it belongs to.
func TestFABlockedBehindARunningTurnSettlesAtOnce(t *testing.T) {
	faFast(t, time.Hour)
	h, fake := fastHC(t)
	faGets(fake, "8 working", "9 blocked")
	fake.OnCLI("send", faSendReply("true", "working", 8))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if status, err := h.AgentPrompt(ctx, "hc:t7", "go", 0); err != nil || status != herdrcli.StatusBlocked {
		t.Errorf("AgentPrompt = %q, %v, want blocked", status, err)
	}
}

// ------------------------------------------------------------ R19, failed looks

// Looks that go on failing end the wait at its own deadline, as a timeout that says
// so, with the last status anyone saw.
func TestFALooksThatKeepFailingEndAtTheDeadline(t *testing.T) {
	faFast(t, 100*time.Millisecond)
	h, fake := fastHC(t)
	fake.OnRPC("terminal.get", faLookReply("0 working"), herdrtest.RPCError("unavailable", "core is restarting"))
	fake.OnCLI("send", faSendReply("true", "idle", 0))
	start := time.Now()
	status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 400*time.Millisecond)
	if !herdrcli.Code(err, CodeTimeout) || !strings.Contains(err.Error(), "core is restarting") {
		t.Errorf("err = %v, want the timeout class with the reason", err)
	}
	if status != herdrcli.StatusWorking {
		t.Errorf("status = %q, want working, the last one seen", status)
	}
	if took := time.Since(start); took < 400*time.Millisecond || took > 5*time.Second {
		t.Errorf("took %s for a 400ms deadline", took)
	}
}

// A look that hangs does not hold the caller past the deadline it gave.
func TestFAHungLookDoesNotOutlastTheDeadline(t *testing.T) {
	faFast(t, 100*time.Millisecond)
	old := faLastLook
	faLastLook = 200 * time.Millisecond
	t.Cleanup(func() { faLastLook = old })
	h, fake := fastHC(t)
	h.CallTimeout = 30 * time.Second
	fake.OnRPC("terminal.get", faLookReply("0 working"), herdrtest.Hang())
	fake.OnCLI("send", faSendReply("true", "idle", 0))
	start := time.Now()
	if _, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 500*time.Millisecond); !herdrcli.Code(err, CodeTimeout) {
		t.Errorf("err = %v, want the timeout class", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %s for a 500ms deadline", took)
	}
}

// A cancelled context ends the wait at once, also while looks are failing and also
// in the middle of one.
func TestFACancelEndsAWaitAtOnce(t *testing.T) {
	for name, look := range map[string]herdrtest.Reply{
		"looks failing": herdrtest.RPCError("unavailable", "core is restarting"),
		"look hanging":  herdrtest.Hang(),
	} {
		t.Run(name, func(t *testing.T) {
			faFast(t, time.Hour)
			runWaitPoll = time.Hour // only the cancel can end the pause between looks
			h, fake := fastHC(t)
			h.CallTimeout = time.Hour
			fake.OnRPC("terminal.get", faLookReply("0 working"), look)
			fake.OnCLI("send", faSendReply("true", "idle", 0))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var cancelled time.Time
			go func() {
				for i := 0; i < 1000 && len(fake.RPC("terminal.get")) < 2; i++ {
					time.Sleep(10 * time.Millisecond)
				}
				time.Sleep(100 * time.Millisecond)
				cancelled = time.Now()
				cancel()
			}()
			_, err := h.AgentPrompt(ctx, "hc:t7", "go", 0)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v, want the cancellation", err)
			}
			if late := time.Since(cancelled); late > 3*time.Second {
				t.Errorf("ended %s after the cancel", late)
			}
		})
	}
}

// The look before the send is no different: one that fails is made again, and when
// none succeeds nothing was typed, which is the class the runner sends again on.
func TestFAFailedLookBeforeTheSendIsRetried(t *testing.T) {
	faFast(t, 100*time.Millisecond)
	h, fake := fastHC(t)
	h.SendRetryFor = 5 * time.Second
	fake.OnRPC("terminal.get", herdrtest.RPCError("unavailable", "core is restarting"), faLookReply("0 idle"), faLookReply("1 idle"))
	fake.OnCLI("send", faSendReply("true", "idle", 0))
	if status, err := h.AgentPrompt(context.Background(), "hc:t7", "go", 5*time.Second); err != nil || status != herdrcli.StatusIdle {
		t.Errorf("AgentPrompt = %q, %v, want idle", status, err)
	}

	h2, fake2 := fastHC(t)
	fake2.OnRPC("terminal.get", herdrtest.RPCError("unavailable", "core is restarting"))
	if _, err := h2.AgentPrompt(context.Background(), "hc:t7", "go", 5*time.Second); !herdrcli.Code(err, CodePromptStalled) {
		t.Errorf("err = %v, want agent_prompt_stalled: nothing was typed", err)
	}
	if n := len(fake2.CLI("send")); n != 0 {
		t.Errorf("%d sends to a terminal nobody could look at", n)
	}
}

// AgentWait is the same loop: a failed look, the first included, is not an answer,
// and error is a settled status.
func TestFAAgentWaitToleratesAFailedLookAndSettlesOnError(t *testing.T) {
	faFast(t, 100*time.Millisecond)
	h, fake := fastHC(t)
	down := herdrtest.RPCError("unavailable", "core is restarting")
	fake.OnRPC("terminal.get", down, faLookReply("1 working"), faLookReply("1 working"), down, faLookReply("2 error"))
	fake.OnCLI("wait", herdrtest.Out("{}"))
	if err := h.AgentWait(context.Background(), "hc:t7", 5*time.Second); err != nil {
		t.Errorf("AgentWait: %v", err)
	}

	h2, fake2 := fastHC(t)
	fake2.OnRPC("terminal.get", down)
	if err := h2.AgentWait(context.Background(), "hc:t7", 300*time.Millisecond); !herdrcli.Code(err, CodeTimeout) {
		t.Errorf("err = %v, want the timeout class at the deadline", err)
	}
}

// ---------------------------------------------------------------- R23, launch

func faLaunchRig(t *testing.T, run herdrtest.Reply, labels map[string]string) (*HC, *herdrtest.Fake) {
	t.Helper()
	old := faLaunchLookFor
	faLaunchLookFor = 600 * time.Millisecond
	t.Cleanup(func() { faLaunchLookFor = old })
	h, fake := fastHC(t)
	fake.OnRPC("terminal.list", herdrtest.Result(runList()))
	fake.OnCLI("run", run)
	fake.OnRPC("terminal.get", herdrtest.RPCError("not_found", "no terminal"), herdrtest.Result(runTerm("t17", "live", 0, "idle", labels)))
	return h, fake
}

// A launch that failed without hc saying why is looked for, also when it was the
// caller's own context that cut it, and also when the terminal shows up only on the
// second look. What is found comes back with the error.
func TestFAUnansweredLaunchReturnsItsTerminalWithTheError(t *testing.T) {
	spec := runSpec()
	mine := map[string]string{LabelRun: spec.RunID}
	t.Run("no readable error", func(t *testing.T) {
		h, _ := faLaunchRig(t, herdrtest.Fail(1, "connection reset"), mine)
		got, err := h.Launch(context.Background(), spec)
		if err == nil || got == nil || got.TabID != "hc:t17" || got.PaneID != "hc:t17" {
			t.Errorf("Launch = %+v, %v, want hc:t17 with the error", got, err)
		}
	})
	t.Run("exit 0 without an address", func(t *testing.T) {
		// hc ran it, so this one is a launch that worked.
		h, _ := faLaunchRig(t, herdrtest.Out(""), nil)
		got, err := h.Launch(context.Background(), spec)
		if err != nil || got == nil || got.TabID != "hc:t17" {
			t.Errorf("Launch = %+v, %v, want hc:t17: one look for it had failed", got, err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		h, fake := faLaunchRig(t, herdrtest.Hang(), mine)
		h.CallTimeout = 30 * time.Second
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go func() {
			for i := 0; i < 1000 && len(fake.CLI("run")) == 0; i++ {
				time.Sleep(10 * time.Millisecond)
			}
			cancel()
		}()
		got, err := h.Launch(ctx, spec)
		if !errors.Is(err, context.Canceled) || got == nil || got.TabID != "hc:t17" {
			t.Errorf("Launch = %+v, %v, want hc:t17 with the cancellation", got, err)
		}
	})
}

// A terminal of that name that is another run's is not this launch's to hand out:
// the caller would close it. And an error hc explains needs no search.
func TestFALaunchNeverClaimsAnotherRunsTerminal(t *testing.T) {
	h, _ := faLaunchRig(t, herdrtest.Fail(1, "connection reset"), map[string]string{LabelRun: "another"})
	if got, err := h.Launch(context.Background(), runSpec()); err == nil || got != nil {
		t.Errorf("Launch = %+v, %v, want no Launched: t17 belongs to another run", got, err)
	}
	h2, fake2 := faLaunchRig(t, herdrtest.CLIError("name_taken", "already named"), map[string]string{LabelRun: runSpec().RunID})
	if got, err := h2.Launch(context.Background(), runSpec()); err == nil || got != nil {
		t.Errorf("Launch = %+v, %v, want no Launched", got, err)
	}
	if n := len(fake2.RPC("terminal.get")); n != 0 {
		t.Errorf("%d lookups after an answer that was plain", n)
	}
}
