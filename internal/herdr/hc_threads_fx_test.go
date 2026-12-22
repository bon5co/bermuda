package herdr

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bon5co/bermuda/v4/internal/herdr/herdrtest"
)

// R7 (S2.7): the 20 s cap on one target is a deadline. An attempt still in
// flight when it passes is cancelled, and no new attempt starts. The tests use a
// scaled cap with wide margins: the first run of the stub in a test process costs
// about 200 ms.

// R3: with the virtual record unreadable the live set is still complete for the
// real spaces: they may be closed, and the virtual half is simply absent.
func TestFXLiveSpacesRealSpacesCanBeClosedWhenOnlyTheVirtualRecordFails(t *testing.T) {
	h := spacesFake(t, herdrtest.Result(appDocJSON), herdrtest.RPCError("unavailable", "core is restarting"))
	got, err := h.ThrLiveSpaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.CanClose || !got.FxCanCloseReal || len(got.Real) != 2 || len(got.Virtual) != 0 {
		t.Errorf("got %+v, want only the real spaces closable", got)
	}
}

func TestFXLiveSpacesBothHalvesReadCanCloseEverythingAndNoLayoutCanCloseNothing(t *testing.T) {
	h := spacesFake(t, herdrtest.Result(appDocJSON), herdrtest.Result(spacesDocJSON))
	if got, err := h.ThrLiveSpaces(context.Background()); err != nil || !got.CanClose || !got.FxCanCloseReal {
		t.Errorf("both documents read: %+v, %v", got, err)
	}
	h = spacesFake(t, herdrtest.Result(`{"value":{"spaces":[]},"version":4}`), herdrtest.RPCError("unavailable", "x"))
	if got, err := h.ThrLiveSpaces(context.Background()); err != nil || got.CanClose || got.FxCanCloseReal {
		t.Errorf("no real space and no virtual record: %+v, %v, want nothing closable", got, err)
	}
	h = spacesFake(t, herdrtest.Result(`{"value":null,"version":0}`), herdrtest.Result(spacesDocJSON))
	if got, err := h.ThrLiveSpaces(context.Background()); err != nil || got.CanClose || got.FxCanCloseReal {
		t.Errorf("no layout: %+v, %v, want nothing closable", got, err)
	}
}

func fxCountSends(f *herdrtest.Fake) int { return len(f.CLI("send")) }

// Refusals fill the early part of the cap, then an attempt hangs. It is cut at
// the cap, not at the call deadline, and nothing is started after that.
func TestFXNotifyCancelsTheAttemptInFlightAtTheCapAndStartsNoMore(t *testing.T) {
	h, fake := fastHC(t)
	h.CallTimeout = 30 * time.Second
	h.SendRetryEvery, h.SendRetryFor, h.SendTotal = 20*time.Millisecond, time.Hour, 1500*time.Millisecond
	fake.OnCLI("send", herdrtest.Replies(
		herdrtest.Repeat(herdrtest.CLIError("unavailable", "t7 is still starting"), 3),
		herdrtest.Hang())...)

	start := time.Now()
	err := h.AgentNotify(context.Background(), "hc:t7", "hi")
	took := time.Since(start)
	if err == nil || !strings.HasPrefix(err.Error(), "not delivered: ") {
		t.Fatalf("err = %v, want not delivered", err)
	}
	if !IsKind(err, "timeout") || !strings.Contains(err.Error(), "no answer within") {
		t.Errorf("err = %v, want the cancelled attempt's own timeout, which says how long it waited", err)
	}
	if took < time.Second || took > 4*time.Second {
		t.Errorf("took %s: want about the 1.5s cap, not the 30s call deadline and not before the hung attempt started", took)
	}
	sent := fxCountSends(fake)
	if sent != 4 {
		t.Errorf("hc send ran %d times, want 3 refusals and the hung attempt", sent)
	}
	time.Sleep(400 * time.Millisecond)
	if after := fxCountSends(fake); after != sent {
		t.Errorf("a send started after the cap: %d before, %d after", sent, after)
	}
}

// Refusals alone: the cap is reached by retrying, and the last refusal is what
// is reported, with no attempt started once there is no real budget left.
func TestFXNotifyStartsNoAttemptWhenTheCapLeavesNoBudget(t *testing.T) {
	h, fake := fastHC(t)
	h.SendRetryEvery, h.SendRetryFor, h.SendTotal = 50*time.Millisecond, time.Hour, 800*time.Millisecond
	fake.OnCLI("send", herdrtest.CLIError("unavailable", "still starting"))

	start := time.Now()
	err := h.AgentNotify(context.Background(), "hc:t7", "hi")
	took := time.Since(start)
	if !IsKind(err, "unavailable") || !strings.Contains(err.Error(), "not delivered: still starting") {
		t.Fatalf("err = %v, want not delivered with the refusal", err)
	}
	if took > 3*time.Second {
		t.Errorf("took %s, want about the 800ms cap", took)
	}
	sent := fxCountSends(fake)
	if sent < 2 {
		t.Errorf("hc send ran %d times, want it to keep retrying until the cap", sent)
	}
	time.Sleep(400 * time.Millisecond)
	if after := fxCountSends(fake); after != sent {
		t.Errorf("a send started after the cap: %d before, %d after", sent, after)
	}
}

// The other side: an attempt that is slow but answers inside the cap is not cut.
func TestFXNotifyDoesNotCutAnAttemptThatAnswersInsideTheCap(t *testing.T) {
	h, fake := fastHC(t)
	h.CallTimeout = 30 * time.Second
	h.SendRetryEvery, h.SendRetryFor, h.SendTotal = 20*time.Millisecond, time.Hour, 3*time.Second
	fake.OnCLI("send", herdrtest.Replies(
		herdrtest.CLIError("unavailable", "still starting"),
		herdrtest.Out(`{"started":true,"turn":1}`).After(800*time.Millisecond))...)

	if err := h.AgentNotify(context.Background(), "hc:t7", "hi"); err != nil {
		t.Fatalf("AgentNotify = %v, want the slow answer inside the cap to count", err)
	}
	if n := fxCountSends(fake); n != 2 {
		t.Errorf("hc send ran %d times, want the refusal and the slow delivery", n)
	}
}

// A name target is looked up first, and the lookup is part of the same cap: a
// slow lookup leaves the send less time, not a fresh 20 s.
func TestFXNotifyCountsTheLookupOfANameAgainstTheCap(t *testing.T) {
	h, fake := fastHC(t)
	h.CallTimeout = 30 * time.Second
	h.SendRetryEvery, h.SendRetryFor, h.SendTotal = 20*time.Millisecond, time.Hour, 2*time.Second
	fake.OnRPC("terminal.list", thrList(thrTerm{addr: "t7", labels: map[string]string{"bermuda.agent": "bm-nightly"}}).After(1500*time.Millisecond))
	fake.OnCLI("send", herdrtest.Hang())

	start := time.Now()
	err := h.AgentNotify(context.Background(), "bm-nightly", "hi")
	took := time.Since(start)
	if err == nil || !strings.HasPrefix(err.Error(), "not delivered: ") {
		t.Fatalf("err = %v", err)
	}
	// Lookup 1.5 s, then the hung send: without the shared cap that is the lookup
	// plus the send's own 2 s, over 3.5 s. With it, the send gets what is left.
	if took < 1900*time.Millisecond || took > 3*time.Second {
		t.Errorf("took %s, want about the 2s cap over lookup and send together", took)
	}
	if n := fxCountSends(fake); n != 1 {
		t.Errorf("hc send ran %d times, want the one hung attempt", n)
	}
}

// A cap too small for anything never reads as a delivery: whether the lookup
// is cut or finishes with nothing left, the result is "not delivered" and
// nothing is typed. (A zero total handed to Send would mean its 20 s default,
// and an expired one would return no error at all.)
func TestFXNotifyWithACapOfOneMillisecondDeliversNothing(t *testing.T) {
	h, fake := fastHC(t)
	h.SendTotal = time.Millisecond
	fake.OnRPC("terminal.list", thrList(thrTerm{addr: "t7", labels: map[string]string{"bermuda.agent": "bm-nightly"}}))
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))
	err := h.AgentNotify(context.Background(), "bm-nightly", "hi")
	if err == nil || !strings.HasPrefix(err.Error(), "not delivered: ") {
		t.Fatalf("err = %v, want not delivered", err)
	}
	if n := fxCountSends(fake); n != 0 {
		t.Errorf("hc send ran %d times inside a 1ms cap", n)
	}
}

// A lookup that outlasts the cap ends the delivery before anything is typed.
func TestFXNotifyTypesNothingWhenTheLookupUsesUpTheCap(t *testing.T) {
	h, fake := fastHC(t)
	h.CallTimeout = 30 * time.Second
	h.SendRetryEvery, h.SendRetryFor, h.SendTotal = 20*time.Millisecond, time.Hour, 600*time.Millisecond
	fake.OnRPC("terminal.list", herdrtest.Result(`{"terminals":[]}`).After(5*time.Second))
	fake.OnCLI("send", herdrtest.Out(`{"started":true}`))

	start := time.Now()
	err := h.AgentNotify(context.Background(), "bm-nightly", "hi")
	if err == nil || !strings.HasPrefix(err.Error(), "not delivered: ") {
		t.Fatalf("err = %v", err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %s, want the lookup cut at the 600ms cap", took)
	}
	if n := fxCountSends(fake); n != 0 {
		t.Errorf("hc send ran %d times after the cap had passed", n)
	}
}
