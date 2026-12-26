// Package dates finds document dates (SPEC §10.4). It is pure (§5.1): the current time and the
// date window are passed in.
package dates

import (
	"fmt"
	"time"
)

// Date is a calendar date (§5.3). Day 0 means that only the month is known (§10.4, C133).
type Date struct{ Y, M, D int }

// Parse reads YYYY-MM-DD, or YYYY-MM for a date without a day (C133).
func Parse(s string) (Date, error) {
	if t, err := time.Parse("2006-01", s); err == nil {
		return Date{Y: t.Year(), M: int(t.Month())}, nil
	}
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return Date{}, err
	}
	return FromTime(t), nil
}

// String returns YYYY-MM-DD, or YYYY-MM without a day.
func (d Date) String() string {
	if d.MonthOnly() {
		return fmt.Sprintf("%04d-%02d", d.Y, d.M)
	}
	return fmt.Sprintf("%04d-%02d-%02d", d.Y, d.M, d.D)
}

// MonthOnly reports whether d has a month but no day (C133).
func (d Date) MonthOnly() bool { return d.D == 0 && d.M != 0 }

// First and Last are the days a date stands for: the day itself, or the first and the last day of
// its month.
func (d Date) First() Date {
	if d.MonthOnly() {
		d.D = 1
	}
	return d
}

// Last is the last day a date stands for; see First.
func (d Date) Last() Date {
	if d.MonthOnly() {
		return FromTime(time.Date(d.Y, time.Month(d.M)+1, 0, 0, 0, 0, 0, time.UTC))
	}
	return d
}

// AddDays is the day n days after d.
func (d Date) AddDays(n int) Date { return FromTime(d.time().AddDate(0, 0, n)) }

// Valid reports whether d is a real calendar date or month.
func (d Date) Valid() bool {
	if d.MonthOnly() {
		d.D = 1
	}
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

// Contains reports whether d lies within the window (inclusive); for a month, one of its days.
func (w Window) Contains(d Date) bool {
	if !d.Valid() {
		return false
	}
	today := w.Today.time()
	from := today.AddDate(-w.PastYears, 0, 0)
	to := today.AddDate(0, 0, w.FutureDays)
	return !d.Last().time().Before(from) && !d.First().time().After(to)
}
