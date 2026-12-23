package ui

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/naming"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// Review items (Waiting for you, C103) and their actions (§18.2, §18.5, Appendix J.2). The item page is in item.go.

const (
	queuePageSize  = 50
	commandTimeout = 60 * time.Second // §5.2: then 504; the command still completes
)

var reviewIDRE = regexp.MustCompile(`^rv-[0-9]{6}$`)

type reviewItem struct {
	ID, FileID, Status, Reason string
	Virtual                    bool
	Version                    int64
	Created                    string
	CreatedSeq                 int64
	Fields                     []string
	Proposal                   *decide.Proposal
	Name, Type, FileStatus     string
	Root, Rel                  string
	Own                        map[string]pipeline.Scheme // folders of its account or client, by category
}

const itemColumns = `SELECT r.id, r.file_id, r.status, r.reason, r.virtual, r.version, r.created_at, r.created_seq, COALESCE(r.fields, ''),
	COALESCE(r.proposal_json, ''), f.original_name, COALESCE(f.type, ''), f.status, COALESCE(f.root, ''), COALESCE(f.rel_path, '')
	FROM review_items r JOIN files f ON f.file_id = r.file_id `

// listedItem: real items always; in dry run (the argument) also the virtual item of the last
// decision for a file that is still in the inbox (§14.1).
const listedItem = `(r.virtual = 0 OR (? AND f.status = 'inbox' AND NOT EXISTS (
	SELECT 1 FROM events e WHERE e.file_id = r.file_id AND e.event = 'decision' AND e.seq > r.created_seq)))`

func scanItem(scan func(...any) error) (reviewItem, error) {
	var it reviewItem
	var fields, proposal string
	if err := scan(&it.ID, &it.FileID, &it.Status, &it.Reason, &it.Virtual, &it.Version, &it.Created, &it.CreatedSeq, &fields, &proposal,
		&it.Name, &it.Type, &it.FileStatus, &it.Root, &it.Rel); err != nil {
		return it, err
	}
	json.Unmarshal([]byte(fields), &it.Fields)
	if proposal != "" {
		var p decide.Proposal
		if json.Unmarshal([]byte(proposal), &p) == nil {
			it.Proposal = &p
		}
	}
	return it, nil
}

func (s *Server) loadItem(id string) (reviewItem, error) {
	var it reviewItem
	if !reviewIDRE.MatchString(id) {
		return it, sql.ErrNoRows
	}
	err := s.b.Read(func(db *sql.DB) error {
		var err error
		if it, err = scanItem(db.QueryRow(itemColumns+`WHERE r.id = ?`, id).Scan); err != nil {
			return err
		}
		it.Own, err = pipeline.OwnSchemes(db, s.b.View().Policy, it.FileID)
		return err
	})
	return it, err
}

// complete: the proposal can be approved as it is.
func (it reviewItem) complete() bool {
	p := it.Proposal
	return p != nil && p.Category != "" && p.Issuer != "" && p.Date != "" && it.Reason != decide.ReasonPaymentOpen
}

// values are the pre-filled values of the form.
func (it reviewItem) values() pipeline.ResolveValues {
	v := pipeline.ResolveValues{LearnScheme: true}
	if p := it.Proposal; p != nil {
		v.Category, v.Issuer, v.Date, v.Payment, v.Suffix = p.Category, p.Issuer, p.Date, p.Payment, p.Suffix
	}
	return v
}

func (it reviewItem) ext() string {
	if it.Root == "inbox" && it.Type != "" { // not renamed yet
		return extract.FileType(it.Type).Ext()
	}
	return strings.TrimPrefix(strings.ToLower(path.Ext(it.Rel)), ".")
}

// computed returns the folder and the file name TidySafe uses for v if the user sets none; ok
// is false while a value is missing or not valid.
func (it reviewItem) computed(p *config.Policy, v pipeline.ResolveValues, text string) (dir, name string, ok bool) {
	if _, known := p.Categories[v.Category]; !known {
		return "", "", false
	}
	date, err := dates.Parse(v.Date)
	if err != nil {
		return "", "", false
	}
	params, known := pipeline.ComputedParams(p, v, date, it.Proposal, it.Own, text, it.ext())
	if !known {
		return "", "", false
	}
	dir, name, err = naming.Target(params)
	return dir, name, err == nil
}

// neighbors finds the items before and after an open item in the order of Waiting for you, its
// position and their number; 0 if the item is not open.
func (s *Server) neighbors(id string) (prev, next string, pos, total int, err error) {
	dry := s.b.View().Policy.Runtime.Mode == config.ModeDryRun
	err = s.b.Read(func(db *sql.DB) error {
		return each(db, `SELECT r.id FROM review_items r JOIN files f ON f.file_id = r.file_id WHERE r.status = 'open' AND `+listedItem+`
			ORDER BY r.created_seq`, func(rows *sql.Rows) error {
			var other string
			err := rows.Scan(&other)
			total++
			switch {
			case other == id:
				pos = total
			case pos == 0:
				prev = other
			case next == "":
				next = other
			}
			return err
		}, dry)
	})
	if pos == 0 {
		return "", "", 0, total, err
	}
	return prev, next, pos, total, err
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// --- actions ---

// bulkApprove files the selected documents as proposed (§14.1), in supervised mode (§18.4).
func (s *Server) bulkApprove(w http.ResponseWriter, r *http.Request, user string) {
	refuse := func(code int, text string) { s.renderDashboard(w, r, user, code, &flash{Error: true, Text: text}) }
	if s.b.View().Policy.Runtime.Mode != config.ModeSupervised {
		refuse(http.StatusConflict, "Several documents can be approved at once in supervised mode only. Nothing was moved.")
		return
	}
	ids := r.PostForm["ids[]"]
	if len(ids) == 0 || len(ids) > pipeline.MaxBulkApprove {
		refuse(http.StatusUnprocessableEntity, fmt.Sprintf("Select 1 to %d documents. Nothing was moved.", pipeline.MaxBulkApprove))
		return
	}
	shown := map[string]int64{} // versions[] has "<id>:<version>" for every row, checked or not
	for _, e := range r.PostForm["versions[]"] {
		id, n, _ := strings.Cut(e, ":")
		shown[id], _ = strconv.ParseInt(n, 10, 64)
	}
	versions := make([]int64, len(ids))
	for i, id := range ids {
		if !reviewIDRE.MatchString(id) {
			refuse(http.StatusUnprocessableEntity, "The selection is not valid. Nothing was moved.")
			return
		}
		versions[i] = shown[id] // 0 never matches
	}
	ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
	defer cancel()
	res, err := s.b.BulkApproveItems(ctx, ids, versions, "ui:"+user)
	if err != nil {
		code, text, _ := s.explain(err)
		refuse(code, text)
		return
	}
	text := fmt.Sprintf("%d documents were filed.", len(res.Done))
	if len(res.Done) == 1 {
		text = "1 document was filed."
	}
	if res.Failed != "" {
		_, why, _ := s.explain(res.Err)
		s.redirectWith(w, r, "/", flash{Error: true, Text: text + " Stopped at " + res.Failed + ": " + why})
		return
	}
	s.redirect(w, r, "/", text)
}

// resolve handles the four actions of an item (§14.1).
func (s *Server) resolve(action string) userHandler {
	return func(w http.ResponseWriter, r *http.Request, user string) {
		it, err := s.loadItem(r.PathValue("id"))
		if err != nil {
			s.noItem(w, r, user, err)
			return
		}
		version, _ := strconv.ParseInt(r.PostFormValue("version"), 10, 64) // 0 never matches: 409
		act := action
		var v *pipeline.ResolveValues
		if action == pipeline.ActionFile {
			field := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
			v = &pipeline.ResolveValues{Category: field("category"), Issuer: field("issuer"), Date: formDate(s.b.View().Policy, field("category"), field("date"), field("month_only")),
				Dir: formDir(s.b.View().Policy, field("dir")), Name: field("name"), Payment: field("payment"), Suffix: field("suffix"), LearnScheme: r.PostFormValue("learn_scheme") != ""}
			if !s.b.View().Policy.HasPayment(v.Category) {
				v.Payment = "" // the field belongs to invoices
			}
			same := it.values()
			same.LearnScheme = v.LearnScheme
			if it.complete() && *v == same {
				act = pipeline.ActionApprove // the proposal as it is: an approval, nothing was entered
			}
		}
		after := "/" // the next document waiting for the user, after the last one the Dashboard (C103)
		if _, next, _, _, err := s.neighbors(it.ID); err == nil && next != "" {
			after = "/waiting/" + next
		}
		ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
		defer cancel()
		res, err := s.b.ResolveItem(ctx, it.ID, act, v, version, "ui:"+user)
		if err != nil {
			code, text, fields := s.explain(err)
			s.renderItem(w, r, user, code, &flash{Error: true, Text: text}, v, fields)
			return
		}
		show := masker(s.b.View().Policy, r.URL.Query())
		switch action {
		case pipeline.ActionUnfile:
			s.redirect(w, r, after, show(it.Name)+" was left unfiled.")
		case pipeline.ActionReopen:
			s.redirect(w, r, "/waiting/"+it.ID, "The item is open again.")
		default:
			text := show(it.Name + " was filed as " + shownDir(s.b.View().Policy, res.Target) + ".")
			if v != nil && v.LearnScheme && v.Name != "" && !strings.Contains(v.Name, v.Date) { // §11.1
				text += " The learned name has no date, so the next documents of this sender differ only by _2, _3 and so on."
			}
			s.redirect(w, r, after, text)
		}
	}
}

// explain turns a command error into status, message and field errors (§18.2, §18.3, §5.2).
func (s *Server) explain(err error) (int, string, pipeline.FieldErrors) {
	var fe pipeline.FieldErrors
	if errors.As(err, &fe) {
		if t, ok := fe["proposal"]; ok {
			return http.StatusUnprocessableEntity, "Nothing was moved. The proposal is " + t + ".", fe
		}
		return http.StatusUnprocessableEntity, "Nothing was moved. Please correct the marked fields.", fe
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) { // timeout, or the browser gave up
		return http.StatusGatewayTimeout, "TidySafe is busy and has not answered yet. The action is still carried out; reload the page in a moment.", nil
	}
	var ce *control.Error
	if errors.As(err, &ce) {
		switch ce.Code {
		case control.CodeConflict:
			return http.StatusConflict, sentence(ce.Message), nil
		case control.CodeHalted, control.CodeKillSwitch:
			return http.StatusLocked, "Nothing was changed. Resume TidySafe on the Mac first.", nil
		case control.CodeNotFound:
			return http.StatusNotFound, sentence(ce.Message), nil
		case control.CodeBusy:
			return http.StatusServiceUnavailable, "TidySafe is busy. Nothing was changed; try again in a moment.", nil
		}
	}
	s.log.Error("review action failed", "error", err.Error())
	return http.StatusInternalServerError, "The action failed; see the log on the Mac.", nil
}

// sentence makes a message of the pipeline readable on its own.
func sentence(t string) string {
	if t == "" {
		return t
	}
	return strings.ToUpper(t[:1]) + strings.TrimSuffix(t[1:], ".") + "."
}
