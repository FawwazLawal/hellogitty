package main

import (
	"context"
	"time"

	"github.com/FawwazLawal/hellogitty/internal/config"
)

// pollCheck is how often the repo poll asks whether it is due. It is short
// so that, after the machine wakes, the poll runs within a minute of falling
// due rather than whenever a full-interval ticker next fires.
const pollCheck = time.Minute

// pollLoop runs poll at once, then again each time interval has passed by
// the wall clock since the last run began, checking whenever ticks fires.
// Go's tickers and timers count monotonic time, which on macOS stops while
// the machine sleeps, so a ticker of interval alone can fire up to a whole
// interval late after a wake. Due-ness is therefore read from wall-clock
// readings (Unix time, which carries no monotonic part), and a run that
// fell due during sleep happens once, not once per missed interval.
func pollLoop(ctx context.Context, interval time.Duration, now func() time.Time, ticks <-chan time.Time, poll func()) {
	var last int64 // the Unix nanoseconds the last run began at; 0 before the first, so it runs at once
	for {
		// Due when an interval has passed since the last run began, or when
		// the clock has gone back past it (set by hand, or corrected): then
		// the wait restarts from now rather than until the clock catches up.
		if t := now().UnixNano(); t-last >= int64(interval) || t < last {
			last = t
			poll()
		}
		select {
		case <-ctx.Done():
			return
		case <-ticks:
		}
	}
}

// newTicker starts the ticker the repo poll checks on and returns its
// channel and its stop. A test replaces it to see the period asked for.
var newTicker = func(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTicker(d)
	return t.C, t.Stop
}

// checkEvery is how often the repo poll checks whether it is due: each
// minute, or each interval when that is shorter, so a poll interval under
// a minute is kept too.
func checkEvery(interval time.Duration) time.Duration {
	if interval > 0 && interval < pollCheck {
		return interval
	}
	return pollCheck
}

// pollNow is the wall clock the repo poll reads. A test replaces it.
var pollNow = time.Now

// runRepoPoll is the repo poll as the server runs it, until ctx ends: poll
// every cfg.PollInterval by the wall clock, checked on a ticker of
// checkEvery.
func runRepoPoll(ctx context.Context, cfg *config.Config, poll func()) {
	ticks, stop := newTicker(checkEvery(cfg.PollInterval))
	defer stop()
	pollLoop(ctx, cfg.PollInterval, pollNow, ticks, poll)
}

// pollWork is one scheduled poll: poll the repositories, then rewrite the
// inbox and the unreplied list from what it found.
func pollWork(cycle func() int, writeInbox, writeUnreplied func()) func() {
	return func() {
		cycle()
		writeInbox()
		writeUnreplied()
	}
}
