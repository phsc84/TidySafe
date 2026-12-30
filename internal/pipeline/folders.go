package pipeline

import (
	"slices"
	"strings"

	"github.com/phsc84/tidysafe/internal/naming"
)

// Does the archive say where the next document of a sender, account or client belongs, and how it is named
// (§10.8, C213, C216, C217)? The latest document tells, unless those before it speak against it.

// settledRefs: so many latest documents in one folder settle the question, as for the payment method.
const settledRefs = 3

// placed is an archived document: its date and the scheme of its folder, or that of its name.
type placed struct{ date, dir string }

// otherFolders are the folders that are as likely as that of the latest document; nil if that one is clear.
// docs are in the order of their dates, the latest first. It is not clear
//   - if documents of the latest date are in different folders, or
//   - if the documents went from this folder to another one and back, and the latest three are not all in it.
//
// Documents that moved to a new folder once are there from now on.
func otherFolders(docs []placed) []string {
	if len(docs) == 0 {
		return nil
	}
	here := func(p placed) bool { return strings.EqualFold(p.dir, docs[0].dir) }
	var others []string
	add := func(p placed) {
		if !here(p) && !slices.ContainsFunc(others, func(o string) bool { return strings.EqualFold(o, p.dir) }) {
			others = append(others, p.dir)
		}
	}
	settled := len(docs) >= settledRefs && !slices.ContainsFunc(docs[:settledRefs], func(p placed) bool { return !here(p) })
	for i := 0; i < len(docs); {
		n := i + 1
		for n < len(docs) && docs[n].date == docs[i].date {
			n++
		}
		if i > 0 && len(others) > 0 && slices.ContainsFunc(docs[i:n], here) {
			return others // it was here, elsewhere, and is here again
		}
		if i == 0 || !slices.ContainsFunc(docs[i:n], here) {
			for _, p := range docs[i:n] {
				add(p)
			}
		}
		if i == 0 && len(others) > 0 {
			return others // on one day
		}
		if settled {
			return nil
		}
		i = n
	}
	return nil
}

// otherFolders is that for the references of one sender in a category, the latest first. A reference without
// a learned folder is in the folder of the category.
func (d *Daemon) otherFolders(category string, refs []reference) []string {
	docs := make([]placed, len(refs))
	for i, r := range refs {
		if docs[i] = (placed{r.docDate, r.dirPattern}); r.dirPattern == "" {
			docs[i].dir = d.cfg.Policy.Categories[category].Dir
		}
	}
	return otherFolders(docs)
}

// clearName is the name scheme of the latest reference of one sender in a category, the latest first. It is ""
// (the template of the category) if another name is as likely: it can say something that is not true of the
// next document, such as the contract (C217) or the number of the invoice (C219). text is that of the document.
func (d *Daemon) clearName(refs []reference, text string) string {
	docs := make([]placed, len(refs))
	for i, r := range refs {
		docs[i] = placed{r.docDate, r.namePattern}
	}
	if len(docs) == 0 || otherFolders(docs) != nil || refs[0].namePattern == "" {
		return ""
	}
	first := refs[0] // where the name comes from: the others got it, also from an older version
	for _, r := range refs {
		if r.namePattern == first.namePattern && r.archivedSeq < first.archivedSeq {
			first = r
		}
	}
	if naming.ForeignNumber(first.namePattern, d.cachedText(first.fileID), text) {
		return ""
	}
	return first.namePattern
}
