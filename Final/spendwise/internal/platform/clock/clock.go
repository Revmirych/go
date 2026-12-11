// Package clock provides the time source used by the application services.
package clock

import "time"

// System is the real clock.
type System struct{}

// Now returns the current UTC time.
func (System) Now() time.Time { return time.Now().UTC() }

// Fixed is a frozen clock used by tests.
type Fixed struct{ T time.Time }

// Now returns the frozen time.
func (f Fixed) Now() time.Time { return f.T }

// Advance moves the frozen clock forward.
func (f *Fixed) Advance(d time.Duration) { f.T = f.T.Add(d) }
