package herdr

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

func TestSendTypesTextAndReturnsTheStartedTurn(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnCLI("send", herdrtest.Out(`{"started":true,"status":"working","turn":3}`))

	res, err := h.Send(context.Background(), "hc:t7", "[thread g] ada: hello world")
	if err != nil {
		t.Fatalf("Send: %v", err)
	}
	if !res.Started || res.Turn != 3 {
		t.Errorf("result = %+v", res)
	}
	calls := fake.CLI("send")
	if len(calls) != 1 || len(calls[0].Args) != 4 || calls[0].Args[1] != "t7" || calls[0].Args[2] != "--" || calls[0].Args[3] != "[thread g] ada: hello world" {
		t.Fatalf("hc was run as %v, want send t7 -- <text> with the prefix stripped", calls)
	}
}

// Text that starts with a dash is text: real hc 0.1.23 reads "send t7 '- fix'"
// as an unknown option and types nothing, so the text always follows "--".
func TestSendPassesDashLedTextAfterTheOptionTerminator(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	for _, text := range []string{"- fix the build", "--force", "-"} {
		if _, err := h.Send(context.Background(), "t7", text); err != nil {
			t.Fatalf("Send(%q): %v", text, err)
		}
	}
	for i, c := range fake.CLI("send") {
		if len(c.Args) != 4 || c.Args[2] != "--" {
			t.Errorf("call %d = %v, want the text after --", i, c.Args)
		}
	}
}

// A send cancelled while waiting to retry is a cancellation, not "nothing could
// be typed": the second is what S3.5 turns into agent_prompt_stalled and the
// runner resends.
func TestSendCancelledWhileRetryingReportsTheCancellation(t *testing.T) {
	h, fake := fastHC(t)
	h.SendRetryEvery, h.SendRetryFor, h.SendTotal = 2*time.Second, time.Minute, time.Minute
	fake.OnCLI("send", herdrtest.CLIError("unavailable", "still starting"))
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(300 * time.Millisecond); cancel() }()
	_, err := h.Send(ctx, "t7", "hi")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want it to wrap context.Canceled", err)
	}
	if IsKind(err, "unavailable") {
		t.Errorf("err = %v still reads as the unavailable refusal", err)
	}
}

// The first send to a terminal that has only just started is refused with
// "unavailable" and nothing is typed; trying again a moment later works.
func TestSendRetriesWhileUnavailable(t *testing.T) {
	h, fake := fastHC(t)
	h.SendRetryFor, h.SendTotal = 5*time.Second, 10*time.Second // a fake call costs ~15ms; leave room
	fake.OnCLI("send", herdrtest.Replies(
		herdrtest.Repeat(herdrtest.CLIError("unavailable", "t7 is still starting: its output has not settled"), 3),
		herdrtest.Out(`{"started":true,"turn":1}`))...)

	start := time.Now()
	res, err := h.Send(context.Background(), "t7", "hi")
	if err != nil || !res.Started {
		t.Fatalf("Send = %+v, %v", res, err)
	}
	if n := len(fake.CLI("send")); n != 4 {
		t.Errorf("send attempted %d times, want 4 (three refusals, one success)", n)
	}
	if took := time.Since(start); took < 3*h.SendRetryEvery {
		t.Errorf("took %s: the retries were not spaced by SendRetryEvery (%s)", took, h.SendRetryEvery)
	}
}

// Retries stop at SendRetryFor, and the error left is the last refusal.
func TestSendGivesUpAfterTheRetryWindow(t *testing.T) {
	h, fake := fastHC(t)
	h.SendRetryEvery, h.SendRetryFor, h.SendTotal = 20*time.Millisecond, 400*time.Millisecond, 10*time.Second
	fake.OnCLI("send", herdrtest.CLIError("unavailable", "still starting"))

	start := time.Now()
	_, err := h.Send(context.Background(), "t7", "hi")
	took := time.Since(start)

	if !IsKind(err, "unavailable") {
		t.Fatalf("err = %v, want the last unavailable refusal", err)
	}
	// A fake call costs 15ms idle and several times that on a loaded machine, so
	// only the shape is asserted: it retried, it did not retry forever, and it
	// stopped about when the window closed.
	n := len(fake.CLI("send"))
	if n < 2 || n > 25 {
		t.Errorf("send attempted %d times in a 400ms window every 20ms", n)
	}
	if took < 300*time.Millisecond || took > 5*time.Second {
		t.Errorf("gave up after %s, want about the 400ms window", took)
	}
}

func TestSendDoesNotRetryOtherErrors(t *testing.T) {
	for _, kind := range []string{"not_found", "blocked", "finished", "status_mismatch"} {
		t.Run(kind, func(t *testing.T) {
			h, fake := fastHC(t)
			fake.OnCLI("send", herdrtest.CLIError(kind, "no"))
			_, err := h.Send(context.Background(), "t7", "hi")
			if !IsKind(err, kind) {
				t.Fatalf("err = %v", err)
			}
			if n := len(fake.CLI("send")); n != 1 {
				t.Errorf("send attempted %d times for %s, want 1", n, kind)
			}
		})
	}
}

// The total per target is a hard cap: an attempt that hangs is cut at what is
// left of it, not at the full call deadline.
func TestSendTotalCapBoundsAHungAttempt(t *testing.T) {
	h, fake := fastHC(t)
	h.CallTimeout = 5 * time.Second
	h.SendTotal, h.SendRetryFor = 250*time.Millisecond, 10*time.Second
	fake.OnCLI("send", herdrtest.Hang())

	start := time.Now()
	_, err := h.Send(context.Background(), "t7", "hi")
	took := time.Since(start)
	if !IsKind(err, "timeout") {
		t.Fatalf("err = %v, want the attempt's timeout", err)
	}
	if took > 2*time.Second {
		t.Errorf("took %s, want about the 250ms total cap rather than the 5s call deadline", took)
	}
}

// Refusals use up the total too, even when the retry window would allow more.
func TestSendTotalCapStopsRetriesBeforeTheWindowEnds(t *testing.T) {
	h, fake := fastHC(t)
	h.SendRetryEvery, h.SendRetryFor, h.SendTotal = 10*time.Millisecond, time.Hour, 800*time.Millisecond
	fake.OnCLI("send", herdrtest.CLIError("unavailable", "x"))
	start := time.Now()
	_, err := h.Send(context.Background(), "t7", "hi")
	if !IsKind(err, "unavailable") || time.Since(start) > 2*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
}

func TestSendStopsWhenTheContextEnds(t *testing.T) {
	h, fake := fastHC(t)
	h.SendRetryEvery = 50 * time.Millisecond
	fake.OnCLI("send", herdrtest.CLIError("unavailable", "x"))
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	start := time.Now()
	_, err := h.Send(ctx, "t7", "hi")
	if err == nil || time.Since(start) > time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(start))
	}
}

func TestSendDefaultsAreTheSpecsNumbers(t *testing.T) {
	h := &HC{}
	if h.sendRetryEvery() != time.Second || h.sendRetryFor() != 15*time.Second || h.sendTotal() != 20*time.Second {
		t.Fatalf("defaults = %s / %s / %s, want 1s / 15s / 20s", h.sendRetryEvery(), h.sendRetryFor(), h.sendTotal())
	}
}

// An exit-0 answer that is not JSON still means the text was typed.
func TestSendWithAnUnreadableAnswerStillSucceeds(t *testing.T) {
	h, fake := fastHC(t)
	fake.OnCLI("send", herdrtest.Out("ok"))
	res, err := h.Send(context.Background(), "t7", "hi")
	if err != nil || !res.Started {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}

func TestErrorConstructorsAreTheClassesTheRunnerBranchesOn(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code string
	}{
		{"timeout", TimeoutError("no settle after %s", "5m"), "timeout"},
		{"stalled", PromptStalledError("nothing typed into %s", "t7"), "agent_prompt_stalled"},
		{"busy", PaneBusyError("t7 not ready"), "agent_pane_busy"},
		{"gone agent", GoneError("bm-x"), "agent_not_found"},
		{"gone workspace", WorkspaceGoneError("hc:vs-x"), "workspace_not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !herdrcliCode(tc.err, tc.code) {
				t.Fatalf("herdrcli.Code(%v, %q) = false", tc.err, tc.code)
			}
			// Still the class after the runner wraps it.
			wrapped := errors.Join(errors.New("start agent"), tc.err)
			if !herdrcliCode(wrapped, tc.code) {
				t.Errorf("the class is lost once wrapped")
			}
		})
	}
	if e := TimeoutError("after %s", "5m"); e.Message != "after 5m" {
		t.Errorf("message = %q", e.Message)
	}
	if e := GoneError("bm-x"); e.Message != "agent target bm-x not found" {
		t.Errorf("message = %q", e.Message)
	}
}
