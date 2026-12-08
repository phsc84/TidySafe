// Package dates finds document dates (SPEC §10.4). It is pure (§5.1): the current time and the
// date window are passed in.
package dates

import (
	"fmt"
	"time"
)

// Date is a calendar date (§5.3).
type Date struct{ Y, M, D int }

// String returns YYYY-MM-DD.
func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Y, d.M, d.D) }

// Valid reports whether d is a real calendar date.
func (d Date) Valid() bool {
	if d.Y < 1 || d.M < 1 || d.M > 12 || d.D < 1 {
		return false
	}
	t := time.Date(d.Y, time.Month(d.M), d.D, 0, 0, 0, 0, time.UTC)
	return t.Year() == d.Y && int(t.Month()) == d.M && t.Day() == d.D
}

// FromTime returns the calendar date of t in its location.
func FromTime(t time.Time) Date { return Date{t.Year(), int(t.Month()), t.Day()} }

func (d Date) time() time.Time { return time.Date(d.Y, time.Month(d.M), d.D, 0, 0, 0, 0, time.UTC) }

// Window is the accepted date range (§7.1 extraction.date_window, relative to Clock.Now() in
// ui.timezone, §10.4).
type Window struct {
	Today      Date
	PastYears  int
	FutureDays int
}

// Contains reports whether d lies within the window (inclusive).
func (w Window) Contains(d Date) bool {
	if !d.Valid() {
		return false
	}
	today := w.Today.time()
	from := today.AddDate(-w.PastYears, 0, 0)
	to := today.AddDate(0, 0, w.FutureDays)
	t := d.time()
	return !t.Before(from) && !t.After(to)
}
