package api

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"net/http"
	"net/url"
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
	{"postponed", "Postponed"}, {"blocked", "Blocked"}, {"unfiled", "Left unfiled"}, {"trash", "In the trash"}, {"returned", "Moved to Downloads"},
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
	d                docState
	arrived, ruleID  string
	result, decided  string
	sortPlace, nameK string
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

// findDocuments reads the filters and the documents they match, in the order asked for. A filter
// that cannot be read is b.Error, and then nothing is listed.
func (s *Server) findDocuments(q url.Values, v pipeline.View) (documentsBody, *listState, []docItem, error) {
	get := func(k string) string { return strings.TrimSpace(q.Get(k)) }
	from, to, text := get("from"), get("to"), get("q")
	var b documentsBody
	result, method, category := get("result"), get("method"), get("category")
	l := newList(q, docColumns, "arrived")
	b.Error = l.errorMessage

	var f eventFilter
	lo, hi, msg := period(from, to, v.Policy.Location)
	if msg != "" {
		b.Error = msg
	}
	if lo != "" {
		f.add("d.ts >= ?", lo)
	}
	if hi != "" {
		f.add("d.ts < ?", hi)
	}
	known := result == ""
	b.Results = []option{{Label: "Any result"}}
	for _, o := range docResults {
		b.Results = append(b.Results, option{ID: o.id, Label: o.label})
		known = known || o.id == result
	}
	if !known {
		b.Error = "This result does not exist."
	}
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
	if category != "" {
		f.add("f.category = ?", category)
	}
	if text != "" {
		like := likeArg(text)
		cond, args := `f.original_name LIKE ? ESCAPE '\' OR f.issuer LIKE ? ESCAPE '\' OR f.rel_path LIKE ? ESCAPE '\'`, []any{like, like, like}
		if filePartRE.MatchString(text) {
			id := strings.ToLower(text)
			cond, args = cond+" OR (f.file_id >= ? AND f.file_id < ?)", append(args, id, id+"g") // "g" follows every hex digit
		}
		f.add("("+cond+")", args...)
	}
	b.Filtered = len(f.where) > 0 || result != ""
	dry := v.Policy.Runtime.Mode == config.ModeDryRun

	var items []docItem
	err := s.b.Read(func(db *sql.DB) error {
		cats := map[string]bool{}
		if err := each(db, `SELECT DISTINCT f.category FROM files f WHERE COALESCE(f.category, '') <> ''
			AND EXISTS (SELECT 1 FROM events e WHERE e.file_id = f.file_id AND e.event = 'file_detected') ORDER BY 1`, func(rows *sql.Rows) error {
			var c string
			err := rows.Scan(&c)
			cats[c] = true
			b.Categories = append(b.Categories, option{ID: c, Label: categoryLabel(v.Policy, c)})
			return err
		}); err != nil {
			return err
		}
		if category != "" && !cats[category] { // keep the choice in the form
			b.Categories = append(b.Categories, option{ID: category, Label: categoryLabel(v.Policy, category)})
		}
		if b.Error != "" {
			return nil
		}
		where := ""
		if len(f.where) > 0 {
			where = " WHERE " + strings.Join(f.where, " AND ")
		}
		if err := each(db, `SELECT `+fileFields+`, d.ts,
			COALESCE((SELECT c.data->>'rule_id' FROM events c WHERE c.file_id = f.file_id AND c.event = 'classification' ORDER BY c.seq DESC LIMIT 1), '')
			FROM files f JOIN (SELECT file_id, MIN(ts) AS ts FROM events WHERE event = 'file_detected' AND file_id IS NOT NULL GROUP BY file_id) d
			ON d.file_id = f.file_id`+where, func(rows *sql.Rows) error {
			var it docItem
			var err error
			it.d.f, err = scanFile(func(dest ...any) error { return rows.Scan(append(dest, &it.arrived, &it.ruleID)...) })
			items = append(items, it)
			return err
		}, f.args...); err != nil {
			return err
		}
		for i := range items { // after the list is read: the test index has one connection
			d, err := loadDocState(db, dry, items[i].d.f)
			if err != nil {
				return err
			}
			items[i].d = d
		}
		return nil
	})
	if err != nil || b.Error != "" {
		return b, l, nil, err
	}

	ids := map[string]string{}
	for _, o := range docResults {
		ids[o.label] = o.id
	}
	kept := items[:0]
	for _, it := range items {
		it.result = it.d.result()
		if result != "" && ids[it.result] != result {
			continue
		}
		f := it.d.f
		it.decided = decidedBy(f.method, it.ruleID)
		it.sortPlace, it.nameK = sortText(f.root+"/"+f.rel), sortText(f.name)
		kept = append(kept, it)
	}
	items = kept
	key := func(it docItem) string {
		f := it.d.f
		switch l.key {
		case "name":
			return it.nameK
		case "category":
			return sortText(categoryLabel(v.Policy, f.category))
		case "sender":
			return sortText(f.issuer)
		case "date":
			return f.date
		case "method":
			return it.decided
		case "result":
			return it.result
		case "place":
			return it.sortPlace
		}
		return it.arrived
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		return l.less(key(a), key(b), a.arrived > b.arrived || a.arrived == b.arrived && a.d.f.id < b.d.f.id)
	})
	b.Total = len(items)
	return b, l, items, nil
}

// loadDocuments builds one page of the list.
func (s *Server) loadDocuments(q url.Values) (documentsBody, *listState, error) {
	v := s.b.View()
	b, l, items, err := s.findDocuments(q, v)
	if err != nil {
		return b, l, err
	}
	show := masker(v.Policy, q)
	var lo, hi int
	lo, hi, b.Pages = l.pages(len(items))
	b.Page = l.page
	for _, it := range items[lo:hi] {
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
	b, _, items, err := s.findDocuments(q, v)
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
