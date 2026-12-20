package ui

import (
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/journal"
	"golang.org/x/text/unicode/norm"
)

// What Documents and Log share (§18.5 UI rework, C105, C106): a period of days, columns that sort
// by a header link, and links that keep the filters.

const listPageSize = 50

// column is a column that sorts; first is the direction of its first click.
type column struct{ key, label, class, first string }

// sortHeader is a column header as the template shows it.
type sortHeader struct {
	Label, Class, URL string
	Mark              string // ▲ or ▼ at the column the list is sorted by
	Aria              string // aria-sort
}

// listState is what a list page was asked for; every link keeps it.
type listState struct {
	path         string
	filters      [][2]string // in the order of the form
	sort, dir    string      // as asked; "" for the default
	key, keyDir  string      // in force
	page         int
	defaultKey   string
	columns      []column
	extra        url.Values // kept in every link, e.g. view
	errorMessage string
}

// newList reads sort, dir and page; a sort or dir that does not exist is an error.
func newList(path string, q url.Values, columns []column, defaultKey string) *listState {
	l := &listState{path: path, sort: q.Get("sort"), dir: q.Get("dir"), page: pageParam(q, "page"), defaultKey: defaultKey, columns: columns}
	l.key = l.sort
	if l.key == "" {
		l.key = defaultKey
	}
	c, ok := l.column(l.key)
	if !ok {
		l.errorMessage, l.key = "This column does not exist.", defaultKey
		c, _ = l.column(defaultKey)
	}
	switch l.dir {
	case "":
		l.keyDir = c.first
	case "asc", "desc":
		l.keyDir = l.dir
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

// keep adds a filter to the links.
func (l *listState) keep(name, value string) {
	l.filters = append(l.filters, [2]string{name, value})
}

func (l *listState) link(sort, dir string, page int) string {
	u := url.Values{}
	for k, v := range l.extra {
		u[k] = v
	}
	for _, f := range l.filters {
		if f[1] != "" {
			u.Set(f[0], f[1])
		}
	}
	if sort != "" {
		u.Set("sort", sort)
	}
	if dir != "" {
		u.Set("dir", dir)
	}
	if page > 1 {
		u.Set("page", strconv.Itoa(page))
	}
	if len(u) == 0 {
		return l.path
	}
	return l.path + "?" + u.Encode()
}

// headers are the column headers: a click sorts by the column, the same column again turns the
// direction. The filters stay, the page starts again.
func (l *listState) headers() []sortHeader {
	var out []sortHeader
	for _, c := range l.columns {
		h := sortHeader{Label: c.label, Class: c.class}
		dir := c.first
		if c.key == l.key {
			h.Mark, h.Aria, dir = "▲", "ascending", "desc"
			if l.keyDir == "desc" {
				h.Mark, h.Aria, dir = "▼", "descending", "asc"
			}
		}
		h.URL = l.link(c.key, dir, 1)
		out = append(out, h)
	}
	return out
}

// pages limits the page to the list and returns the bounds of its rows and the pager links.
func (l *listState) pages(total int) (lo, hi, pages int, prev, next string) {
	pages = max((total+listPageSize-1)/listPageSize, 1)
	l.page = min(l.page, pages)
	links(&l.page, pages, &prev, &next, func(n int) string { return l.link(l.sort, l.dir, n) })
	lo = min((l.page-1)*listPageSize, total)
	return lo, min(lo+listPageSize, total), pages, prev, next
}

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
