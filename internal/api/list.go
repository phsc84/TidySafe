package api

import (
	"net/url"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/journal"
	"golang.org/x/text/unicode/norm"
)

// What Documents and Log share (C105, C106): a period of days, sorting and pages.

const listPageSize = 50

// column is a column that sorts; first is the direction of its first click.
type column struct{ key, first string }

// listState is what a list was asked for.
type listState struct {
	key, keyDir  string // the order in force
	page         int
	columns      []column
	errorMessage string
}

// newList reads sort, dir and page; a sort or dir that does not exist is an error.
func newList(q url.Values, columns []column, defaultKey string) *listState {
	l := &listState{key: q.Get("sort"), page: pageParam(q, "page"), columns: columns}
	if l.key == "" {
		l.key = defaultKey
	}
	c, ok := l.column(l.key)
	if !ok {
		l.errorMessage, l.key = "This column does not exist.", defaultKey
		c, _ = l.column(defaultKey)
	}
	switch dir := q.Get("dir"); dir {
	case "":
		l.keyDir = c.first
	case "asc", "desc":
		l.keyDir = dir
	default:
		l.errorMessage, l.keyDir = "The order is asc or desc.", c.first
	}
	return l
}

func (l *listState) column(key string) (column, bool) {
	for _, c := range l.columns {
		if c.key == key {
			return c, true
		}
	}
	return column{}, false
}

// pages limits the page to the list and returns the bounds of its rows.
func (l *listState) pages(total int) (lo, hi, pages int) {
	pages = pagesOf(total, listPageSize)
	l.page = min(l.page, pages)
	lo = min((l.page-1)*listPageSize, total)
	return lo, min(lo+listPageSize, total), pages
}

// pagesOf is the number of pages of a list, at least 1.
func pagesOf(total, size int) int { return max((total+size-1)/size, 1) }

// less orders two sort keys in the direction in force; tie is used when they are equal.
func (l *listState) less(a, b string, tie bool) bool {
	if a == b {
		return tie
	}
	if l.keyDir == "asc" {
		return a < b
	}
	return a > b
}

// period turns from and to (days in ui.timezone, both included) into journal times; msg says which
// one cannot be read.
func period(from, to string, loc *time.Location) (lo, hi, msg string) {
	day := func(name, value string, plus int) string {
		if value == "" || msg != "" {
			return ""
		}
		t, err := time.ParseInLocation(time.DateOnly, value, loc)
		if err != nil {
			msg = "“" + name + "” is not a date (YYYY-MM-DD)."
			return ""
		}
		return t.AddDate(0, 0, plus).UTC().Format(journal.TimeLayout)
	}
	lo, hi = day("From", from, 0), day("To", to, 1) // the whole day
	return lo, hi, msg
}

// likeArg is a LIKE pattern for a part of a text; % and _ are no wildcards.
func likeArg(s string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(norm.NFC.String(s)) + "%"
}

// sortText is a text as it sorts for people.
func sortText(s string) string { return strings.ToLower(norm.NFC.String(s)) }
