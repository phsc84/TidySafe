package pipeline

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/decide"
	"github.com/phsc84/tidysafe/internal/extract"
	"github.com/phsc84/tidysafe/internal/journal/event"
	"github.com/phsc84/tidysafe/internal/naming"
)

// Folders by own account or client (M2.11b, §10.8, C42). One bank sends statements for several
// own accounts and tax certificates for several clients, and each of them has its own folder.
// For a category with separate_by, the folder and name scheme belong to the account or client,
// not to the sender.

// Scheme is a learned folder and name scheme (§11.1). Name "" means the category's template.
type Scheme struct {
	Dir, Name string
	Ref       string // file_id of the document it was learned from (shown in the audit trail)
	first     string // file_id of the first document with this name (C219)
}

// docKeys are all keys of a document (§10.8): its own account, its client and the sender's IBAN,
// sorted by kind.
func (d *Daemon) docKeys(ibans []string, text string) []event.SenderKey {
	p := d.cfg.Policy
	keys := []event.SenderKey{}
	if own := extract.OwnIBAN(text, p.Accounts); own != "" {
		keys = append(keys, d.ownKey(config.SeparateByAccount, own))
	}
	var clients []string
	for number := range p.Clients {
		if containsNumber(text, config.Digits(number)) {
			clients = append(clients, config.Digits(number))
		}
	}
	if len(clients) == 1 { // else there is none, or it is not clear which one
		keys = append(keys, d.ownKey(config.SeparateByClient, clients[0]))
	}
	return append(append(keys, d.contractKey(text)...), d.senderKeys(ibans)...)
}

func (d *Daemon) ownKey(kind, value string) event.SenderKey {
	m := hmac.New(sha256.New, d.run.senderKey)
	m.Write([]byte(kind + ":" + value))
	return event.SenderKey{Kind: kind, Hash: hex.EncodeToString(m.Sum(nil))}
}

// contractKey is the key of the one contract whose number the document prints (C264); empty if there is none, or if
// there are several. Several numbers with the same label are one contract, such as a card and the one that replaced it.
func (d *Daemon) contractKey(text string) []event.SenderKey {
	label := ""
	for number, l := range d.cfg.Policy.Contracts {
		if l == label || !containsNumber(text, config.Code(number)) {
			continue
		}
		if label != "" {
			return nil
		}
		label = l
	}
	if label == "" {
		return nil
	}
	return []event.SenderKey{d.ownKey(config.KeyContract, label)}
}

// containsNumber reports whether text contains the number (letters and digits only), with or without the separators
// ". - space" between them. It must not be part of a longer number or word; a part after a
// separator may follow ("0012345.020" contains "0012345").
func containsNumber(text, number string) bool {
	re, err := regexp.Compile("(?i)" + strings.Join(strings.Split(number, ""), `[.\- ]?`))
	if err != nil || number == "" {
		return false
	}
	for _, m := range re.FindAllStringIndex(text, -1) {
		before, _ := utf8.DecodeLastRuneInString(text[:m[0]])
		after, _ := utf8.DecodeRuneInString(text[m[1]:])
		word := func(r rune) bool { return r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsDigit(r)) }
		if !word(before) && before != '.' && before != '-' && !word(after) {
			return true
		}
	}
	return false
}

// OwnSchemes returns, for each category with separate_by, the scheme of the latest reference with
// the document's own account or client. A category without an entry has none: the account or
// client is new, or the document does not name exactly one. Only a reference whose folder was
// learned counts, because the category's own folder says nothing about the account. pr is what is proposed for the
// document, nil if nothing is. text reads the text of a document.
func OwnSchemes(db *sql.DB, p *config.Policy, fileID string, pr *decide.Proposal, text func(fileID string) string) (map[string]Scheme, error) {
	date := ""
	if pr != nil {
		date = pr.Date
	}
	return ownSchemes(db, p, fileID, date, "", text)
}

// ownSchemes looks only at references dated before the day, if one is given (self-test, C127).
func ownSchemes(db *sql.DB, p *config.Policy, fileID, date, before string, text func(string) string) (map[string]Scheme, error) {
	out := map[string]Scheme{}
	for id, c := range p.Categories {
		if c.SeparateBy == "" {
			continue
		}
		s, err := ownScheme(db, p, fileID, id, c.SeparateBy, date, before, text)
		if err != nil {
			return nil, err
		}
		if s.Name != "" && naming.ForeignNumber(s.Name, text(s.first), text(fileID)) {
			s.Name = "" // C219
		}
		if s.Dir != "" && p.Paths.InArchive(s.Dir) {
			out[id] = s
		}
	}
	return out, nil
}

// ownScheme is the scheme of the latest reference with the same own account or client. If several
// have that date (a certificate and its appendix), the more usual name counts. If another folder is as likely
// (otherFolders), there is none, because nothing says where the next document belongs (C213, C216). If only the
// name is not clear, because it went to and fro or two are as usual, the scheme has none (C217). A folder with the
// number of something else, such as another custody account of the client, is none either (C254).
func ownScheme(db *sql.DB, p *config.Policy, fileID, category, kind, docDate, before string, text func(string) string) (Scheme, error) {
	rows, err := db.Query(`SELECT f.file_id, f.dir_pattern, COALESCE(f.name_pattern, ''), COALESCE(f.doc_date, ''), COALESCE(f.archived_seq, 0),
			f.method IN ('user', 'imported'), COALESCE(f.rel_path, '') FROM sender_keys mine
			JOIN sender_keys s ON s.kind = mine.kind AND s.hash = mine.hash
			JOIN files f ON f.file_id = s.file_id
			WHERE mine.file_id = ? AND mine.kind = ? AND f.file_id <> mine.file_id AND f.category = ?
			AND COALESCE(f.dir_pattern, '') <> '' AND `+refWhere+olderWhere+`
			ORDER BY COALESCE(f.doc_date, '') DESC, f.archived_seq DESC`, fileID, kind, category, before, before)
	if err != nil {
		return Scheme{}, err
	}
	defer rows.Close()
	var latest []Scheme
	var docs, names []placed
	newest, uses := "", map[Scheme]int{}
	type origin struct {
		id  string
		seq int64
	}
	first := map[string]origin{}
	placedIn, allIn := map[string][]string{}, map[string][]string{}
	for rows.Next() {
		var s Scheme
		var date, rel string
		var seq int64
		var placedByUser bool
		if err := rows.Scan(&s.Ref, &s.Dir, &s.Name, &date, &seq, &placedByUser, &rel); err != nil {
			return Scheme{}, err
		}
		s.Dir, s.Name = yearlyDir(s.Dir, date), naming.FreeDate(s.Name)
		folder := p.LiveDir(path.Dir(rel))
		docs, names = append(docs, placed{date, s.Dir, folder}), append(names, placed{date: date, dir: s.Name})
		if naming.DirMatches(s.Dir, folder) { // it can lie elsewhere (ofOtherNumber)
			allIn[s.Dir] = append(allIn[s.Dir], s.Ref)
			if placedByUser {
				placedIn[s.Dir] = append(placedIn[s.Dir], s.Ref)
			}
		}
		if f, ok := first[s.Name]; !ok || seq < f.seq {
			first[s.Name] = origin{s.Ref, seq}
		}
		if len(latest) == 0 {
			newest = date
		}
		if date == newest {
			latest = append(latest, s)
		}
		uses[Scheme{Dir: s.Dir, Name: s.Name}]++
	}
	if otherFolders(docs, docDate) != nil {
		return Scheme{}, rows.Err()
	}
	best, most, tie := Scheme{}, 0, false
	for _, s := range latest {
		switch n := uses[Scheme{Dir: s.Dir, Name: s.Name}]; {
		case n > most:
			best, most, tie = s, n, false
		case n == most && s.Name != best.Name:
			tie = true
		}
	}
	if tie || otherFolders(oneADay(names, best.Name), docDate) != nil {
		best.Name = ""
	}
	best.first = first[best.Name].id
	if otherNumber(best.Dir, placedIn[best.Dir], allIn[best.Dir], text, text(fileID)) {
		return Scheme{}, rows.Err()
	}
	return best, rows.Err()
}

// oneADay keeps one name of each day: the wanted one if a document of that day has it.
func oneADay(names []placed, wanted string) (out []placed) {
	for _, n := range names {
		if len(out) == 0 || out[len(out)-1].date != n.date {
			out = append(out, n)
		} else if n.dir == wanted {
			out[len(out)-1] = n
		}
	}
	return out
}

// schemeOf is the learned scheme for a document of the category: for a category with separate_by
// that of its account or client, else what the proposal brings (§10.8). ok is false if the
// account or client has no folder yet; the document is then not filed without a folder entered by
// the user.
func schemeOf(p *config.Policy, category string, prop *decide.Proposal, own map[string]Scheme) (s Scheme, ok bool) {
	dir, name := keptScheme(prop, category)
	if p.Categories[category].SeparateBy == "" {
		return Scheme{Dir: dir, Name: name}, true
	}
	if s, found := own[category]; found {
		return s, true
	}
	if prop != nil && prop.Method == "precedent" { // the folder of a similar document, not of this account (C208)
		return Scheme{}, false
	}
	return Scheme{Dir: dir, Name: name}, dir != "" // e.g. after undo: the folder it was in
}
