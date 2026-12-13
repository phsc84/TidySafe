package pipeline

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/decide"
)

// Folders by own account or client (M2.11b, §10.8, C42). One bank sends statements for several
// own accounts and tax certificates for several clients, and each of them has its own folder.
// For a category with separate_by, the folder and name scheme belong to the account or client,
// not to the sender.

// Scheme is a learned folder and name scheme (§11.1). Name "" means the category's template.
type Scheme struct{ Dir, Name string }

// docKeys are all keys of a document (§10.8): its own account, its client and the sender's IBAN,
// sorted by kind.
func (d *Daemon) docKeys(ibans []string, text string) []map[string]any {
	p := d.cfg.Policy
	keys := []map[string]any{}
	add := func(kind string, found []string) {
		if len(found) != 1 {
			return // none, or not clear which one
		}
		m := hmac.New(sha256.New, d.run.senderKey)
		m.Write([]byte(kind + ":" + found[0]))
		keys = append(keys, map[string]any{"kind": kind, "hash": hex.EncodeToString(m.Sum(nil))})
	}
	var own []string
	for _, i := range ibans {
		if _, ok := p.Accounts[i]; ok {
			own = append(own, i)
		}
	}
	add(config.SeparateByAccount, own)
	var clients []string
	for number := range p.Clients {
		if containsNumber(text, number) {
			clients = append(clients, config.Digits(number))
		}
	}
	add(config.SeparateByClient, clients)
	return append(keys, d.senderKeys(ibans)...)
}

// containsNumber reports whether text contains the number, with or without the separators
// ". - space" between its digits. It must not be part of a longer number or word; a part after a
// separator may follow ("0012345.020" contains "0012345").
func containsNumber(text, number string) bool {
	re, err := regexp.Compile(strings.Join(strings.Split(config.Digits(number), ""), `[.\- ]?`))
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
// learned counts, because the category's own folder says nothing about the account.
func OwnSchemes(db *sql.DB, p *config.Policy, fileID string) (map[string]Scheme, error) {
	out := map[string]Scheme{}
	for id, c := range p.Categories {
		if c.SeparateBy == "" {
			continue
		}
		var s Scheme
		err := db.QueryRow(`SELECT f.dir_pattern, COALESCE(f.name_pattern, '') FROM sender_keys mine
			JOIN sender_keys s ON s.kind = mine.kind AND s.hash = mine.hash
			JOIN files f ON f.file_id = s.file_id
			WHERE mine.file_id = ? AND mine.kind = ? AND f.file_id <> mine.file_id AND f.category = ?
			AND COALESCE(f.dir_pattern, '') <> '' AND `+refWhere+`
			ORDER BY COALESCE(f.doc_date, '') DESC, f.archived_seq DESC LIMIT 1`, fileID, c.SeparateBy, id).Scan(&s.Dir, &s.Name)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return nil, err
		case p.Paths.InArchive(s.Dir):
			out[id] = s
		}
	}
	return out, nil
}

// schemeOf is the learned scheme for a document of the category: for a category with separate_by
// that of its account or client, else what the proposal brings (§10.8). ok is false if the
// account or client has no folder yet; the document is then not filed without a folder entered by
// the user.
func schemeOf(p *config.Policy, category string, prop *decide.Proposal, own map[string]Scheme) (s Scheme, ok bool) {
	dir, name := keptScheme(prop, category)
	if p.Categories[category].SeparateBy == "" {
		return Scheme{dir, name}, true
	}
	if s, found := own[category]; found {
		return s, true
	}
	return Scheme{dir, name}, dir != "" // e.g. after undo: the folder it was in
}
