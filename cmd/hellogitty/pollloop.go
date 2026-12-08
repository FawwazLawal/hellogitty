package main

import (
	"context"
	"time"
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
		if t := now().UnixNano(); t-last >= int64(interval) {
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
