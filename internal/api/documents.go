package api

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

// Documents (C105): every document that came in through the inbox, one row each,
// with filters, sorting and a CSV download.

// docResults are the choices of the result filter (the words of docState.result).
var docResults = []struct{ id, label string }{
	{"waiting", "Waiting for you"}, {"filed", "Filed"}, {"would_file", "Would be filed"}, {"duplicate", "Duplicate"},
	{"postponed", "Postponed"}, {"blocked", "Blocked"}, {"unfiled", "Left unfiled"}, {"trash", "In the bin"}, {"returned", "Moved to Downloads"},
	{"removed", "Removed"}, {"moved", "Moved by you"},
}

// docMethods are the choices of "Decided by": the method of the files row.
var docMethods = []struct{ id, label, methods string }{
	{"rule", "Rule", "rule"}, {"archive", "Archive", "archive,precedent"}, {"llm", "Model", "llm,llm_auto"}, {"user", "You", "user"},
}

var docColumns = []column{
	{"arrived", "desc"}, {"name", "asc"}, {"category", "asc"},
	{"sender", "asc"}, {"date", "desc"}, {"method", "asc"},
	{"result", "asc"}, {"place", "asc"},
}

type documentsBody struct {
	Results, Methods, Categories []option
	Rows                         []docRow
	Error                        string
	Filtered                     bool
	Total, Page, Pages           int
}

// docItem is a listed document before it is shown.
type docItem struct {
	d               docState
	arrived, ruleID string
	decided         string
	key             string // what the list sorts by
}

// categoryLabel is the name of a category as every page shows it (C129); a category that is no longer
// in the settings keeps its ID.
func categoryLabel(p *config.Policy, id string) string {
	if c, ok := p.Categories[id]; ok && c.Label != "" {
		return c.Label
	}
	return id
}

// decidedBy names how the category was found (C105).
func decidedBy(method, ruleID string) string {
	switch method {
	case "rule":
		return strings.TrimSpace("Rule " + ruleID)
	case "archive", "precedent":
		return "Archive"
	case "llm", "llm_auto":
		return "Model"
	case "user":
		return "You"
	}
	return "—"
}

// documentQuery is what Documents was asked for.
type documentQuery struct {
	where    eventFilter
	category string
	result   string
	list     *listState
}

// states tells whether the filter or the order needs the state of every document. Else only the
// documents that are shown are looked up: that costs far more than the list itself.
func (q documentQuery) states() bool { return q.result != "" || q.list.key == "result" }

// readDocumentQuery reads the filters. One that cannot be read is b.Error, and then nothing is listed.
func readDocumentQuery(q url.Values, p *config.Policy) (b documentsBody, dq documentQuery) {
	get := func(k string) string { return strings.TrimSpace(q.Get(k)) }
	dq = documentQuery{category: get("category"), result: get("result"), list: newList(q, docColumns, "arrived")}
	b.Error = dq.list.errorMessage
	f := &dq.where

	lo, hi, msg := period(get("from"), get("to"), p.Location)
	if msg != "" {
		b.Error = msg
	}
	if lo != "" {
		f.add("d.ts >= ?", lo)
	}
	if hi != "" {
		f.add("d.ts < ?", hi)
	}
	known := dq.result == ""
	b.Results = []option{{Label: "Any result"}}
	for _, o := range docResults {
		b.Results = append(b.Results, option{ID: o.id, Label: o.label})
		known = known || o.id == dq.result
	}
	if !known {
		b.Error = "This result does not exist."
	}
	method := get("method")
	known = method == ""
	b.Methods = []option{{Label: "Anybody"}}
	for _, m := range docMethods {
		b.Methods = append(b.Methods, option{ID: m.id, Label: m.label})
		if m.id == method {
			known = true
			f.add("instr(',' || ? || ',', ',' || f.method || ',') > 0", m.methods)
		}
	}
	if !known {
		b.Error = "This way of deciding does not exist."
	}
	if dq.category != "" {
		f.add("f.category = ?", dq.category)
	}
	if text := get("q"); text != "" {
		like := likeArg(text)
		cond, args := `f.original_name LIKE ? ESCAPE '\' OR f.issuer LIKE ? ESCAPE '\' OR f.rel_path LIKE ? ESCAPE '\'`, []any{like, like, like}
		if filePartRE.MatchString(text) {
			id := strings.ToLower(text)
			cond, args = cond+" OR (f.file_id >= ? AND f.file_id < ?)", append(args, id, id+"g") // "g" follows every hex digit
		}
		f.add("("+cond+")", args...)
	}
	b.Filtered = len(f.where) > 0 || dq.result != ""
	return b, dq
}

// loadCategories lists the categories of the documents, and the chosen one in any case.
func loadCategories(db *sql.DB, p *config.Policy, chosen string) (out []option, err error) {
	seen := false
	err = each(db, `SELECT DISTINCT f.category FROM files f WHERE COALESCE(f.category, '') <> ''
		AND EXISTS (SELECT 1 FROM events e WHERE e.file_id = f.file_id AND e.event = 'file_detected') ORDER BY 1`, func(rows *sql.Rows) error {
		var c string
		err := rows.Scan(&c)
		seen = seen || c == chosen
		out = append(out, option{ID: c, Label: categoryLabel(p, c)})
		return err
	})
	if chosen != "" && !seen { // keep the choice in the form
		out = append(out, option{ID: chosen, Label: categoryLabel(p, chosen)})
	}
	return out, err
}

// loadDocItems reads the documents the filter matches, without their state.
func loadDocItems(db *sql.DB, f eventFilter) (items []docItem, err error) {
	where := ""
	if len(f.where) > 0 {
		where = " WHERE " + strings.Join(f.where, " AND ")
	}
	err = each(db, `SELECT `+fileFields+`, d.ts,
		COALESCE((SELECT c.data->>'rule_id' FROM events c WHERE c.file_id = f.file_id AND c.event = 'classification' ORDER BY c.seq DESC LIMIT 1), '')
		FROM files f JOIN (SELECT file_id, MIN(ts) AS ts FROM events WHERE event = 'file_detected' AND file_id IS NOT NULL GROUP BY file_id) d
		ON d.file_id = f.file_id`+where, func(rows *sql.Rows) error {
		var it docItem
		var err error
		it.d.f, err = scanFile(func(dest ...any) error { return rows.Scan(append(dest, &it.arrived, &it.ruleID)...) })
		it.decided = decidedBy(it.d.f.method, it.ruleID)
		items = append(items, it)
		return err
	}, f.args...)
	return items, err
}

// loadStates completes the documents. It runs after their list is read: the test index has one connection.
func loadStates(db *sql.DB, dry bool, items []docItem) error {
	for i := range items {
		d, err := loadDocState(db, dry, items[i].d.f)
		if err != nil {
			return err
		}
		items[i].d = d
	}
	return nil
}

// sortDocuments puts the documents into the order asked for; equal ones by arrival, newest first.
func sortDocuments(items []docItem, l *listState, p *config.Policy) {
	key := func(it docItem) string {
		f := it.d.f
		switch l.key {
		case "name":
			return sortText(f.name)
		case "category":
			return sortText(categoryLabel(p, f.category))
		case "sender":
			return sortText(f.issuer)
		case "date":
			return f.date
		case "method":
			return it.decided
		case "result":
			return it.d.result()
		case "place":
			return sortText(f.root + "/" + f.rel)
		}
		return it.arrived
	}
	for i := range items {
		items[i].key = key(items[i])
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		return l.less(a.key, b.key, a.arrived > b.arrived || a.arrived == b.arrived && a.d.f.id < b.d.f.id)
	})
}

// findDocuments returns the documents the filters match, in the order asked for: the whole list, or one
// page of it. Those returned have their state.
func (s *Server) findDocuments(q url.Values, v pipeline.View, whole bool) (documentsBody, *listState, []docItem, error) {
	b, dq := readDocumentQuery(q, v.Policy)
	dry := v.Policy.Runtime.Mode == config.ModeDryRun
	var items []docItem
	err := s.b.Read(func(db *sql.DB) error {
		var err error
		if b.Categories, err = loadCategories(db, v.Policy, dq.category); err != nil || b.Error != "" {
			return err
		}
		if items, err = loadDocItems(db, dq.where); err != nil {
			return err
		}
		if dq.states() {
			if err := loadStates(db, dry, items); err != nil {
				return err
			}
		}
		if dq.result != "" {
			items = slices.DeleteFunc(items, func(it docItem) bool { return resultID(it.d.result()) != dq.result })
		}
		sortDocuments(items, dq.list, v.Policy)
		b.Total = len(items)
		if !whole {
			var lo, hi int
			lo, hi, b.Pages = dq.list.pages(len(items))
			b.Page = dq.list.page
			items = items[lo:hi]
		}
		if dq.states() {
			return nil
		}
		return loadStates(db, dry, items)
	})
	if err != nil {
		return b, dq.list, nil, err
	}
	if b.Error != "" {
		_, _, b.Pages = dq.list.pages(0)
		b.Page = dq.list.page
		return b, dq.list, nil, nil
	}
	return b, dq.list, items, nil
}

// resultID is the choice of the result filter for a result in words.
func resultID(label string) string {
	for _, o := range docResults {
		if o.label == label {
			return o.id
		}
	}
	return ""
}

// loadDocuments builds one page of the list.
func (s *Server) loadDocuments(q url.Values) (documentsBody, *listState, error) {
	v := s.b.View()
	b, l, items, err := s.findDocuments(q, v, false)
	if err != nil {
		return b, l, err
	}
	show := masker(v.Policy, q)
	for _, it := range items {
		b.Rows = append(b.Rows, s.listedDoc(v.Policy, show, it))
	}
	return b, l, nil
}

// listedDoc is the row of a listed document.
func (s *Server) listedDoc(p *config.Policy, show func(string) string, it docItem) docRow {
	row := s.docRow(p, show, it.d, localTime(it.arrived, p.Location))
	row.Category, row.Date, row.Decided = show(categoryLabel(p, row.Category)), show(row.Date), it.decided
	return row
}

func sendCSV(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="tidysafe-documents.csv"`)
	w.Write(data)
}

// loadCSV lists every document the filters match; problem says which filter cannot be read.
func (s *Server) loadCSV(q url.Values) (data []byte, problem string, err error) {
	v := s.b.View()
	b, _, items, err := s.findDocuments(q, v, true)
	if err != nil || b.Error != "" {
		return nil, b.Error, err
	}
	show := masker(v.Policy, q)
	var buf bytes.Buffer
	buf.WriteString("\ufeff") // Excel reads UTF-8 only with the BOM
	c := csv.NewWriter(&buf)
	c.Comma, c.UseCRLF = ';', true
	c.Write([]string{"Arrived", "Original name", "Category", "Sender", "Date", "Decided by", "Result", "Folder", "File name", "Full place", "file_id"})
	for _, it := range items {
		row := s.listedDoc(v.Policy, show, it)
		var at wire.Place
		if row.place != nil {
			at = *row.place
		}
		full := ""
		_, sep := archiveRoot(v.Policy)
		switch f := it.d.f; {
		case f.status == "archived" && f.root == "archive_root":
			full = show(fullPath(v.Policy, f.rel))
		case at.Folder != "" || at.File != "":
			full = strings.TrimPrefix(at.Folder+sep+at.File, sep)
		}
		folder := at.Folder
		if row.Folder != "" {
			folder = row.Folder
		}
		cells := []string{row.Time, row.Name, row.Category, row.Sender, row.Date, row.Decided, row.Result, folder, at.File, full, row.FileID}
		for i := range cells {
			cells[i] = safeCell(cells[i])
		}
		c.Write(cells)
	}
	c.Flush()
	return buf.Bytes(), "", c.Error()
}

// safeCell keeps a spreadsheet from running a cell as a formula: document names are untrusted (I5).
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
