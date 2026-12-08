package main

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/config"
)

// fakeClock is a wall clock the test moves by hand.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// loopRig runs pollLoop with a fake clock and hand-fed ticks, and records
// the wall time of every poll. tick feeds one check and waits until the
// loop has handled it.
type loopRig struct {
	clock  *fakeClock
	ticks  chan time.Time
	polled chan time.Time
	runs   []time.Time
	cancel context.CancelFunc
	done   chan struct{}
}

func newLoopRig(t *testing.T, interval time.Duration) *loopRig {
	t.Helper()
	r := &loopRig{
		clock:  &fakeClock{t: time.Date(2026, 12, 7, 21, 0, 0, 0, time.UTC)},
		ticks:  make(chan time.Time),
		polled: make(chan time.Time, 16),
		done:   make(chan struct{}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go func() {
		defer close(r.done)
		pollLoop(ctx, interval, r.clock.now, r.ticks, func() { r.polled <- r.clock.now() })
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-r.done:
		case <-time.After(2 * time.Second):
			t.Error("pollLoop did not return after its context was canceled")
		}
	})
	r.drain(t, 1) // the first poll, at start
	return r
}

// drain collects exactly n polls, failing if they do not come.
func (r *loopRig) drain(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case at := <-r.polled:
			r.runs = append(r.runs, at)
		case <-time.After(2 * time.Second):
			t.Fatalf("poll %d of %d did not come (runs so far %v)", i+1, n, r.runs)
		}
	}
}

// tick delivers one check tick; the loop takes it only when it is waiting,
// so after the send the previous check has finished. A second send (the
// next tick) is what proves the first was handled; settle does that.
func (r *loopRig) tick(t *testing.T) {
	t.Helper()
	select {
	case r.ticks <- r.clock.now():
	case <-time.After(2 * time.Second):
		t.Fatal("the loop did not take a tick")
	}
}

// settle makes sure the last tick has been handled: the loop is back
// waiting when it takes another, and this one fires at the same wall time,
// so it can only poll if the last one should have.
func (r *loopRig) settle(t *testing.T) {
	t.Helper()
	r.tick(t)
}

func (r *loopRig) none(t *testing.T) {
	t.Helper()
	select {
	case at := <-r.polled:
		t.Fatalf("an unexpected poll at %v (runs so far %v)", at, r.runs)
	default:
	}
}

// Checks between polls do not poll: the interval is counted from the last
// poll, by the wall clock.
func TestTheRepoPollWaitsItsIntervalBetweenChecks(t *testing.T) {
	r := newLoopRig(t, time.Hour)
	for i := 0; i < 59; i++ {
		r.clock.advance(time.Minute)
		r.tick(t)
	}
	r.settle(t)
	r.none(t)
	r.clock.advance(time.Minute) // 60 minutes since the first poll
	r.tick(t)
	r.drain(t, 1)
	if got := r.runs[1].Sub(r.runs[0]); got != time.Hour {
		t.Errorf("second poll %v after the first; want 1h", got)
	}
}

// After the machine sleeps past the interval, the first check after the
// wake polls at once, and only once; the next poll is a full interval
// after that one.
func TestTheRepoPollCatchesUpOnceAfterASleep(t *testing.T) {
	r := newLoopRig(t, time.Hour)
	r.clock.advance(4 * time.Hour) // asleep: the wall clock moved, no tick came
	r.tick(t)                      // the first check after the wake
	r.drain(t, 1)
	r.settle(t)
	r.none(t)
	if got := r.runs[1].Sub(r.runs[0]); got != 4*time.Hour {
		t.Errorf("the catch-up poll came %v after the first; want at the first check, 4h", got)
	}
	r.clock.advance(59 * time.Minute)
	r.tick(t)
	r.settle(t)
	r.none(t)
	r.clock.advance(time.Minute)
	r.tick(t)
	r.drain(t, 1)
	if got := r.runs[2].Sub(r.runs[1]); got != time.Hour {
		t.Errorf("the poll after the catch-up came %v later; want 1h", got)
	}
}

// The loop ends when its context does.
func TestTheRepoPollStopsWithItsContext(t *testing.T) {
	r := newLoopRig(t, time.Hour)
	r.cancel()
	select {
	case <-r.done:
	case <-time.After(2 * time.Second):
		t.Fatal("pollLoop did not return after its context was canceled")
	}
}

// The check is short enough that a poll that fell due during sleep runs
// within a minute of the wake, well inside a 30-minute staleness watch.
func TestTheRepoPollChecksEveryMinute(t *testing.T) {
	if pollCheck > time.Minute || pollCheck <= 0 {
		t.Errorf("pollCheck %v; want a positive check of at most a minute", pollCheck)
	}
}

// After the clock goes back past the last poll (set by hand, or corrected),
// the next check polls and the wait restarts from there, rather than
// waiting for the clock to catch up.
func TestTheRepoPollRestartsWhenTheClockGoesBack(t *testing.T) {
	r := newLoopRig(t, time.Hour)
	r.clock.advance(-2 * time.Hour)
	r.tick(t)
	r.drain(t, 1)
	r.clock.advance(59 * time.Minute)
	r.tick(t)
	r.settle(t)
	r.none(t)
	r.clock.advance(time.Minute)
	r.tick(t)
	r.drain(t, 1)
	if got := r.runs[2].Sub(r.runs[1]); got != time.Hour {
		t.Errorf("the poll after the restart came %v later; want 1h", got)
	}
}

// runRepoPoll is what the server starts: it must ask for a one-minute
// check, not a ticker as long as the interval, and poll on the interval
// from the config, not on the check.
func TestTheServerRunsTheRepoPollOnAMinuteCheck(t *testing.T) {
	clock := &fakeClock{t: time.Date(2026, 12, 7, 21, 0, 0, 0, time.UTC)}
	ticks := make(chan time.Time)
	asked := make(chan time.Duration, 1)
	old, oldNow := newTicker, pollNow
	newTicker = func(d time.Duration) (<-chan time.Time, func()) { asked <- d; return ticks, func() {} }
	pollNow = clock.now
	defer func() { newTicker, pollNow = old, oldNow }()
	polled := make(chan time.Time, 16)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runRepoPoll(ctx, &config.Config{PollInterval: time.Hour}, func() { polled <- clock.now() })
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("runRepoPoll did not return after its context was canceled")
		}
	}()
	if d := <-asked; d != time.Minute {
		t.Fatalf("the repo poll asked for a %v ticker; want 1m", d)
	}
	select { // at start
	case <-polled:
	case <-time.After(2 * time.Second):
		t.Fatal("no poll at start")
	}
	send := func() {
		select {
		case ticks <- clock.now():
		case <-time.After(2 * time.Second):
			t.Fatal("the loop did not take a tick")
		}
	}
	clock.advance(59 * time.Minute)
	send()
	send() // the first was handled
	select {
	case at := <-polled:
		t.Fatalf("polled at %v, before the hour", at)
	default:
	}
	clock.advance(time.Minute)
	send()
	select {
	case <-polled:
	case <-time.After(2 * time.Second):
		t.Fatal("no poll on the hour")
	}
}

// A poll interval under a minute is kept: the check runs as often as it.
func TestAShortIntervalIsCheckedAsOftenAsItPolls(t *testing.T) {
	for in, want := range map[time.Duration]time.Duration{30 * time.Second: 30 * time.Second, time.Hour: time.Minute, time.Minute: time.Minute, 0: time.Minute} {
		if got := checkEvery(in); got != want {
			t.Errorf("checkEvery(%v) = %v; want %v", in, got, want)
		}
	}
}

// The scheduled poll polls the repositories, then rewrites the inbox and the
// unreplied list, once each, in that order.
func TestAScheduledPollPollsThenWritesBoth(t *testing.T) {
	var got []string
	work := pollWork(
		func() int { got = append(got, "cycle"); return 0 },
		func() { got = append(got, "inbox") },
		func() { got = append(got, "unreplied") },
	)
	work()
	if want := "cycle,inbox,unreplied"; strings.Join(got, ",") != want {
		t.Errorf("a scheduled poll ran %v; want %s", got, want)
	}
}
