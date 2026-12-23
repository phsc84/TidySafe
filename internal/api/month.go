package api

import (
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// Dates without a day in the forms (SPEC §18.6, C133). A calendar always has a day;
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

// noDay reports whether folder and file name are the same with and without the day of the date, so
// that the box would change nothing (C145). It is false while they are not known.
func (it reviewItem) noDay(p *config.Policy, v pipeline.ResolveValues, text string) bool {
	d, err := dates.Parse(v.Date)
	if err != nil {
		return false
	}
	target := func(day int) (dir, name string, ok bool) {
		d.D = day
		v.Date = d.String()
		dir, name, ok = it.computed(p, v, text)
		if v.Dir != "" {
			dir = v.Dir
		}
		if v.Name != "" {
			name = v.Name
		}
		return dir, name, ok
	}
	dir, name, ok := target(max(d.D, 1))
	monthDir, monthName, monthOK := target(0)
	return ok && monthOK && dir == monthDir && name == monthName
}

// monthOnly reports whether the box is ticked.
func monthOnly(date string) bool {
	d, err := dates.Parse(date)
	return err == nil && d.MonthOnly()
}
