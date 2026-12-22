package ui

import (
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
)

// Dates without a day in the forms (SPEC §18.5, C133). A date field of the browser always has a day;
// the box "Only month and year" (month_only) leaves it out.

// formDate is the date a form sends. For invoices named by payment the box is not shown and the day counts.
func formDate(p *config.Policy, category, date, only string) string {
	if d, err := dates.Parse(date); err == nil && only != "" && !p.HasPayment(category) {
		d.D = 0
		return d.String()
	}
	return date
}

// dayField is the value of the date field: the last day of the month for a date without a day.
func dayField(date string) string {
	if d, err := dates.Parse(date); err == nil {
		return d.Last().String()
	}
	return date
}

// monthOnly reports whether the box is ticked.
func monthOnly(date string) bool {
	d, err := dates.Parse(date)
	return err == nil && d.MonthOnly()
}
