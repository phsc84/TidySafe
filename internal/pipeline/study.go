package pipeline

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/dates"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/executor"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/rules"
	"github.com/phsc84/tidysafe/internal/scan"
)

// From a document to its decision (§10): the rules, the archive and the model say what they see, decide
// weighs it. Nothing here journals or moves anything.

// sameAsBefore decides a document again, without journaling anything, after the references have
// changed, and reports whether the result is the one of its last decision. While TidySafe learns
// from a whole archive, the references change every minute; a document waiting in dry run would
// otherwise be journaled each time (§8.3, C50).
func (d *Daemon) sameAsBefore(e scan.Entry, fileID string, ftype extract.FileType, in decide.Input, mode string) bool {
	state := d.decisionState()
	if d.run.checked[fileID] == state {
		return true
	}
	if one[int](d, `SELECT COUNT(*) FROM dryrun_memo WHERE file_id = ? AND fingerprint = ?`, fileID, d.fingerprint) == 0 {
		return false // not decided yet with these settings and this version
	}
	text := d.cachedText(fileID)
	if text == "" || in.TooLarge || !in.TypeOK || in.KnownIn != "" {
		return false
	}
	var seq int64
	var kind, reason, fields, date string
	if !d.row(`SELECT seq, data->>'decision', data->>'reason', COALESCE(data->>'fields', '[]'), COALESCE(data->>'date', '') FROM events
		WHERE file_id = ? AND event = 'decision' ORDER BY seq DESC LIMIT 1`, []any{fileID}, &seq, &kind, &reason, &fields, &date) {
		return false
	}

	facts := d.factsOf(ftype, text)
	dec := d.freeName(e, fileID, ftype, d.study(&study{fileID: fileID, name: e.Name, facts: facts, in: in}, true), facts, mode)
	if dec.Kind == decide.Defer { // the model server is away: the last decision stays until it is back
		d.waitForLLM(e)
		return true
	}

	now, _ := json.Marshal(nonNil(dec.Fields))
	if dec.Kind != kind || dec.Reason != reason || string(now) != fields {
		return false
	}
	switch dec.Kind {
	case decide.File:
		req, err := d.moveRequest(e, fileID, ftype, dec, facts, mode)
		if err != nil || len(req.Names) == 0 || !d.sameTarget(fileID, seq, req.DstDir+"/"+req.Names[0]) {
			return false
		}
	case decide.Review:
		if !d.sameProposal(fileID, seq, dec.Proposal) {
			return false
		}
	default:
		return false
	}
	d.run.checked[fileID] = state
	return true
}

// sameTarget reports whether the decision seq was to file the document as target.
func (d *Daemon) sameTarget(fileID string, seq int64, target string) bool {
	var before string
	return d.row(`SELECT data->>'$.dst.path' FROM events WHERE file_id = ? AND event = 'action_intent' AND seq > ?
		ORDER BY seq LIMIT 1`, []any{fileID, seq}, &before) && before == target
}

// sameProposal reports whether the decision seq asked the user with the proposal pr.
func (d *Daemon) sameProposal(fileID string, seq int64, pr *decide.Proposal) bool {
	var stored sql.NullString
	if !d.row(`SELECT proposal_json FROM review_items WHERE file_id = ? AND created_seq > ? ORDER BY created_seq LIMIT 1`, []any{fileID, seq}, &stored) {
		return false
	}
	var before *decide.Proposal
	if stored.Valid && json.Unmarshal([]byte(stored.String), &before) != nil {
		return false
	}
	return reflect.DeepEqual(before, pr)
}

// study is one look at a document: what is known about it, and what the rules, the archive and the
// model say to it. Looking journals nothing and changes nothing, so it also shows what a decision would
// be (sameAsBefore, the self-test); only handleStable journals what was found.
type study struct {
	fileID, name string
	facts        extract.Facts
	in           decide.Input
	found        []event.Classification // what the methods say, in order
	similar      []precedent            // what similarTo has looked up
	like         []dated                // the archived documents that the proposal is taken from
}

// dated is an archived document and its date.
type dated struct{ fileID, day string }

// datedLike notes the references a proposal is taken from.
func (s *study) datedLike(refs []reference) {
	for _, r := range refs {
		s.like = append(s.like, dated{r.fileID, r.docDate})
	}
}

// note keeps what one method says to the document.
func (s *study) note(c event.Classification) { s.found = append(s.found, c) }

// classification is the part of the event that every method writes (§15.5).
func (d *Daemon) classification(name, method, category, issuer string) event.Classification {
	return event.Classification{OriginalName: name, Method: method, MatchedRules: []string{}, ShadowedRules: []string{},
		Category: category, Issuer: issuer, Fingerprint: d.fingerprint}
}

// study decides a document. One that was not read (too large, encrypted, known) is not classified.
func (d *Daemon) study(s *study, extracted bool) decide.Decision {
	if extracted {
		d.classify(s)
	}
	return decide.Decide(s.in)
}

// factsOf are the facts of a document whose text was read before.
func (d *Daemon) factsOf(t extract.FileType, text string) extract.Facts {
	return extract.Facts{Type: t, Text: text, TextHead: extract.TextHead(text, d.cfg.Policy.Extraction.TextHeadChars), IBANs: extract.IBANs(text)}
}

// freeName sends a document to review whose name is taken.
func (d *Daemon) freeName(e scan.Entry, fileID string, ftype extract.FileType, dec decide.Decision, f extract.Facts, mode string) decide.Decision {
	if !d.nameTaken(e, fileID, ftype, dec, f, mode) {
		return dec
	}
	return decide.Decision{Kind: decide.Review, Reason: decide.ReasonNameTaken, Proposal: dec.Proposal, Fields: []string{"suffix"}}
}

// nameTaken: an invoice would be filed under a name that another document already has, i.e. a
// second one of the same sender, day and method. The user tells them apart with a suffix (C48);
// other documents get _2 … (§11).
func (d *Daemon) nameTaken(e scan.Entry, fileID string, ftype extract.FileType, dec decide.Decision, f extract.Facts, mode string) bool {
	if dec.Kind != decide.File || !d.cfg.Policy.HasPayment(dec.Proposal.Category) {
		return false
	}
	req, err := d.moveRequest(e, fileID, ftype, dec, f, mode)
	if err != nil || len(req.Names) == 0 {
		return false
	}
	path := filepath.Join(d.cfg.Policy.Paths.ArchiveRoot, filepath.FromSlash(req.DstDir), req.Names[0])
	if _, err := os.Lstat(path); err != nil {
		return false
	}
	sum, err := executor.FileSHA256(path)
	return err != nil || sum != fileID // the same document is a duplicate (§11)
}

func typeAllowed(p *config.Policy, t extract.FileType) bool {
	for _, ft := range p.FileTypes {
		if ft == string(t) {
			return true
		}
	}
	return false
}

// classify asks the rules, the archive and the model, in this order, and finds the dates (§10.1, §10.4).
func (d *Daemon) classify(s *study) {
	in, f := &s.in, s.facts
	p := d.cfg.Policy
	res := d.run.rules.Evaluate(rules.Doc{Text: f.Text, TextHead: f.TextHead, Filename: s.name, IBANs: f.IBANs})
	in.Rules = &res
	w := d.dateWindow()
	category, issuer := "", "" // as far as they are known
	known := true
	switch {
	case res.Winner != nil:
		category, issuer = res.Winner.Set.Category, res.Winner.Set.Issuer
		in.RuleDates = decide.InWindow(res.Winner.Dates(f.Text), w)
		d.applyRule(s, res)
	case res.Conflict:
		known = false
	default:
		pr := d.classifyWithoutRule(s, w)
		if known = pr != nil && (in.Archive != nil || in.Precedent != nil || in.LLM.Fail == ""); pr != nil {
			category, issuer = pr.Category, pr.Issuer
			in.NewAccount = p.Categories[category].SeparateBy != "" && pr.DirPattern == ""
		}
	}
	in.Generic = decide.GenericFor(res.Winner, f.Text, w, p.Categories[category].Template == "statement")
	if day, ok := d.startDate(s, category); ok {
		in.Generic, in.Start = dates.Result{Date: day, Found: true}, true
	}
	if known {
		in.Payment = d.payment(category, issuer, f.Text, w)
	}
	d.hintDate(in, s.fileID, f, w)
}

// startDate is the day from which the document says it is valid, if most of the first five archived documents it is
// filed like, and at least two, are dated by theirs (C266): a policy has the day on which it begins in its name, not
// that of its letter.
func (d *Daemon) startDate(s *study, category string) (dates.Date, bool) {
	like, by := s.like[:min(len(s.like), comparedPrecedents)], 0
	if d.cfg.Policy.HasPayment(category) {
		return dates.Date{}, false
	}
	for _, l := range like {
		if l.day != "" && d.profile(l.fileID).start == l.day {
			by++
		}
	}
	if by < 2 || 2*by <= len(like) {
		return dates.Date{}, false
	}
	res := dates.Start(s.facts.Text, d.dateWindow())
	return res.Date, res.Found
}

func (d *Daemon) dateWindow() dates.Window {
	w := d.cfg.Policy.Extraction.DateWindow
	return dates.Window{Today: d.today(), PastYears: w.PastYears, FutureDays: w.FutureDays}
}

// docDate is the date of a document if it is of this category, as the decision finds it (§10.4); for an invoice
// named by payment, the printed one that is nearest to the payment. "" if there is none or it is not clear.
func (d *Daemon) docDate(s *study, category string) string {
	text, w, c := s.facts.Text, d.dateWindow(), d.cfg.Policy.Categories[category]
	if d.cfg.Policy.HasPayment(category) {
		due, invoice := dates.Printed(text, w)
		if !due.Found {
			due = invoice
		}
		return dateText(due.Date, due.Found)
	}
	var winner *rules.Rule
	var ofRule []dates.Date
	if s.in.Rules != nil && s.in.Rules.Winner != nil {
		winner = s.in.Rules.Winner
		ofRule = decide.InWindow(winner.Dates(text), w)
	}
	date, source, ambiguous := decide.ResolveDate(ofRule, decide.GenericFor(winner, text, w, c.Template == "statement"))
	return dateText(date, source != "" && !ambiguous)
}

func dateText(date dates.Date, ok bool) string {
	if !ok {
		return ""
	}
	return date.String()
}

// applyRule notes the winning rule and the scheme for its category and sender.
func (d *Daemon) applyRule(s *study, res rules.Result) {
	in, set := &s.in, res.Winner.Set
	found := d.classification(s.name, "rule", set.Category, set.Issuer)
	found.MatchedRules, found.ShadowedRules, found.RuleID = res.Matched, res.Shadowed, res.Winner.ID
	date := d.docDate(s, set.Category)
	if d.cfg.Policy.Categories[set.Category].SeparateBy != "" {
		own := d.ownScheme(set.Category, s.fileID, date)
		in.DirPattern, in.NamePattern, in.NewAccount = own.Dir, own.Name, own.Dir == ""
		found.DirPattern, found.NamePattern, found.SchemeRef = new(own.Dir), new(own.Name), new(own.Ref)
	} else if like, others := d.senderScheme(set.Category, set.Issuer, s, date); like != (Scheme{}) || others != nil {
		in.DirPattern, in.NamePattern, in.Dirs = like.Dir, like.Name, others
		found.DirPattern, found.NamePattern, found.SchemeRef = new(like.Dir), new(like.Name), new(like.Ref)
	}
	s.note(found)
}

// classifyWithoutRule asks the archive, similar documents and the model; nil if none was asked
// or knows anything.
func (d *Daemon) classifyWithoutRule(s *study, w dates.Window) *decide.Proposal {
	in := &s.in
	var hint *senderHint
	if in.Archive, hint = d.archiveMatch(s); in.Archive != nil {
		return in.Archive
	}
	like := d.findPrecedent(s, hint)
	if (like == nil || like.Category == "" || like.Issuer == "") && d.mayAskModel() {
		in.LLM = d.classifyLLM(s, hint, w)
	}
	switch {
	case like != nil:
		in.Precedent = d.finishPrecedent(s, like, in.LLM)
		return in.Precedent
	case in.LLM != nil:
		return &in.LLM.Proposal
	}
	return nil
}

// hintDate looks for a date to pre-fill in review if no other source has one (§10.4, C126): that of the
// letterhead, else the one the model reads, if a rule or the archive has decided the rest and the model
// was not asked yet.
func (d *Daemon) hintDate(in *decide.Input, fileID string, f extract.Facts, w dates.Window) {
	if in.Rules.Conflict || in.Payment != nil || in.Generic.Found || in.Generic.Ambiguous || len(in.RuleDates) > 0 {
		return
	}
	if r := dates.Letterhead(f.TextHead, w); r.Found {
		in.DateHint, in.DateHintSource = &r.Date, decide.DateFromLetterhead
		return
	}
	if in.LLM != nil || in.Archive == nil && in.Rules.Winner == nil || !d.mayAskModel() {
		return
	}
	res, err := d.askLLM(fileID, llm.Input{Today: w.Today.String(), Text: f.Text, Categories: LLMCategories(d.cfg.Policy)})
	if err != nil {
		return // the document goes to review anyway, without a date
	}
	if out, _, _ := GroundLLM(d.cfg.Policy, f.Text, res.Output, w); out.Date != nil {
		in.DateHint, in.DateHintSource = out.Date, decide.DateFromLLM
	}
}

// senderScheme is the learned scheme of the sender's latest reference of the category, for a document
// a rule decided (§10.8, C116): the rule says what it is, the archive where such documents are.
// Empty if that reference follows the category's defaults, or if there is none. others are the folders that
// are as likely (C216, C254, C256).
func (d *Daemon) senderScheme(category, issuer string, doc *study, date string) (s Scheme, others []string) {
	fileID, text := doc.fileID, doc.facts.Text
	refs, err := d.queryRefs(`FROM files f WHERE f.file_id != ? AND f.category = ? AND `+refWhere+`
		ORDER BY COALESCE(f.doc_date, '') DESC, f.archived_seq DESC`, fileID, category)
	if err != nil {
		d.log.Warn("scheme of the sender not looked up", "file_id", fileID, "error", errorCode(err))
		return s, nil
	}
	if refs = ofIssuer(refs, issuerKey(issuer)); len(refs) == 0 {
		return s, nil
	}
	dir, others := d.nextFolder(category, refs, text, date)
	if name := d.clearName(refs, text, date); dir != "" || name != "" {
		s = Scheme{Dir: dir, Name: name, Ref: refs[0].fileID}
	}
	return s, others
}

// ownScheme is the scheme of the document's account or client in a category with separate_by;
// empty if there is none. date is that of the document, "" if it is not known or says nothing. The keys of the
// document are in the index since extraction_done.
func (d *Daemon) ownScheme(category, fileID, date string) Scheme {
	own, err := ownSchemes(d.ix.DB(), d.cfg.Policy, fileID, date, d.before(), d.cachedText)
	d.readOK(err)
	return own[category]
}

// memoized: a dry-run decision exists for this file, fingerprint and refs_version (§8.3, §10.8).
func (d *Daemon) memoized(fileID string) bool {
	refs, _ := strconv.ParseInt(d.refsVersion(), 10, 64)
	return one[int](d, `SELECT COUNT(*) FROM dryrun_memo WHERE file_id = ? AND fingerprint = ? AND refs_version = ?`, fileID, d.fingerprint, refs) > 0
}

// refsVersion changes with the references of the archive match (§10.8).
func (d *Daemon) refsVersion() string {
	return one[string](d, `SELECT value FROM meta WHERE key = 'refs_version'`)
}

// senderKeys computes the IBAN sender key (§10.8): exactly one IBAN that is not an own account,
// stored as hex(HMAC-SHA256(sender_key, "iban:" + IBAN)). QR-bill keys come with M4.
func (d *Daemon) senderKeys(ibans []string) []event.SenderKey {
	var foreign []string
	for _, i := range ibans {
		if _, own := d.cfg.Policy.Accounts[i]; !own {
			foreign = append(foreign, i)
		}
	}
	if len(foreign) != 1 {
		return []event.SenderKey{}
	}
	m := hmac.New(sha256.New, d.run.senderKey)
	m.Write([]byte("iban:" + foreign[0]))
	return []event.SenderKey{{Kind: "iban", Hash: hex.EncodeToString(m.Sum(nil))}}
}
