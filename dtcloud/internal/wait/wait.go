// Package wait carries the poll pacing the resource waiters share.
//
// Waiters poll the real platform every few seconds. The offline suites' fake
// APIs settle in a known number of reads, so Pace shortens the delays there
// while production keeps each waiter's tuned interval.
package wait

import "time"

// testPace is the ceiling the offline suites poll at. It is short enough that
// the waits cost nothing measurable and long enough to stay a real interval.
const testPace = 10 * time.Millisecond

// shortened is set once, before any test runs, and read from the waiters after
// that -- so it needs no synchronisation.
var shortened bool

// Pace returns the interval a waiter should poll at. In production that is the
// duration asked for, unchanged.
func Pace(d time.Duration) time.Duration {
	if shortened && d > testPace {
		return testPace
	}
	return d
}

// ShortenForTests drops the pacing for an offline suite. It belongs in a
// TestMain, guarded on TF_ACC being unset, so that an acceptance run against
// the real API keeps the production intervals.
func ShortenForTests() {
	shortened = true
}
