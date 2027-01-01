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

// placed is an archived document: its date and the scheme of its folder, or that of its name. lies is the folder
// where it really is, "" if that does not matter.
type placed struct{ date, dir, lies string }

// otherFolders are the folders that are as likely as that of the latest document; nil if that one is clear.
// docs are in the order of their dates, the latest first. It is not clear
//   - if documents of the latest date are in different folders, or
//   - if the documents went from this folder to another one and back, and the latest three are not all in it.
//
// Documents that moved to a new folder once are there from now on.
//
// date is that of the document at hand, "" if it is not known. If it is an old one that comes late, the folder of the
// documents of its own time is as likely, too (C256).
func otherFolders(docs []placed, date string) []string {
	others := otherFoldersNow(docs)
	for _, p := range ofItsTime(docs, date, func(p placed) string { return p.date }) {
		if lies := yearlyDir(p.lies, p.date); strings.EqualFold(p.dir, docs[0].dir) && lies != "" && !naming.DirMatches(p.dir, p.lies) {
			p.dir = lies // the user filed it there without teaching that folder
		}
		if !strings.EqualFold(p.dir, docs[0].dir) && !slices.ContainsFunc(others, func(o string) bool { return strings.EqualFold(o, p.dir) }) {
			others = append(others, p.dir)
		}
	}
	return others
}

// ofItsTime are the documents next to an old one: those of the last day up to its date, or of the first day if all
// are later. docs are in the order of their dates, the latest first. nil if it is not older than the latest one,
// or if its date is not known: then there is a question anyway.
func ofItsTime[T any](docs []T, date string, of func(T) string) []T {
	if date == "" || len(docs) == 0 || date >= of(docs[0]) {
		return nil
	}
	day := ""
	for _, x := range docs {
		if of(x) == "" {
			break // those without a date come last
		}
		if day = of(x); day <= date {
			break
		}
	}
	var out []T
	for _, x := range docs {
		if of(x) == day {
			out = append(out, x)
		}
	}
	return out
}

// otherFoldersNow is that for a document that is later than all of docs.
func otherFoldersNow(docs []placed) []string {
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
func (d *Daemon) otherFolders(category string, refs []reference, date string) []string {
	docs := make([]placed, len(refs))
	for i, r := range refs {
		if docs[i] = (placed{r.docDate, r.dirPattern, r.folder}); r.dirPattern == "" {
			docs[i].dir = d.cfg.Policy.Categories[category].Dir
		}
	}
	return otherFolders(docs, date)
}

// nextFolder is the folder scheme for the next document of one sender in a category, whose text and date are
// given, and the folders that are as likely. refs are the sender's, the latest first, and the latest one tells. Its folder can
// have the number of a contract that is not that of the document (C254): then another folder of the sender is
// proposed if there is one without that, and there is always a question.
func (d *Daemon) nextFolder(category string, refs []reference, text, date string) (dir string, others []string) {
	if dir = refs[0].dirPattern; !d.ofOtherNumber(refs, dir, text) {
		return dir, d.otherFolders(category, refs, date)
	}
	usual := d.cfg.Policy.Categories[category].Dir
	folders := []string{dir}
	add := func(o string) {
		if !slices.ContainsFunc(folders, func(f string) bool { return strings.EqualFold(f, o) }) {
			folders = append(folders, o)
		}
	}
	for _, r := range refs {
		if r.dirPattern == "" {
			r.dirPattern = usual
		}
		add(r.dirPattern)
	}
	best := max(0, slices.IndexFunc(folders, func(f string) bool { return !d.ofOtherNumber(refs, f, text) }))
	add(usual)
	if dir = folders[best]; dir == usual {
		dir = ""
	}
	return dir, slices.Delete(folders, best, best+1)
}

// ofOtherNumber reports whether a folder scheme has a number that the documents there show and this text does not.
// The documents the user put there tell, if there are any: TidySafe can have put a wrong one there. One with this
// scheme that lies elsewhere, because the user filed it there without teaching that folder, says nothing.
func (d *Daemon) ofOtherNumber(refs []reference, dir, text string) bool {
	var placed, all []string
	learned := false
	for _, r := range refs {
		if r.dirPattern != dir {
			continue
		}
		learned = true
		if naming.DirMatches(dir, r.folder) {
			all = append(all, r.fileID)
			if r.placed {
				placed = append(placed, r.fileID)
			}
		}
	}
	return learned && otherNumber(dir, placed, all, d.cachedText, text)
}

// otherNumber is that for the file IDs of the documents in the folder: those the user put there, and all.
func otherNumber(dir string, placed, all []string, read func(fileID string) string, text string) bool {
	if len(placed) == 0 {
		placed = all
	}
	if !naming.ForeignNumber(dir, "", text) { // no number, or the text shows it
		return false
	}
	return !slices.ContainsFunc(placed, func(id string) bool { return !naming.ForeignNumber(dir, read(id), text) })
}

// clearName is the name scheme of the latest reference of one sender in a category, the latest first. It is ""
// (the template of the category) if another name is as likely: it can say something that is not true of the
// next document, such as the contract (C217) or the number of the invoice (C219). text and date
// are those of the document.
func (d *Daemon) clearName(refs []reference, text, date string) string {
	docs := make([]placed, len(refs))
	for i, r := range refs {
		docs[i] = placed{date: r.docDate, dir: r.namePattern}
	}
	if len(docs) == 0 || otherFolders(docs, date) != nil || refs[0].namePattern == "" {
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
