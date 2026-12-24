package pipeline

// What a comparison of the archive with the index means (§12.7): a decision without side effects.

type syncMove struct {
	entry knownFile
	to    archiveFile
	how   string
}

// syncPlan is the outcome of comparing the archive with the index.
type syncPlan struct {
	needHash []archiveFile // content needed before anything can be said; the rest is then empty
	moves    []syncMove
	removed  []knownFile   // deleted or replaced
	missing  int           // removed entries without any file at their path
	added    []archiveFile // not in the index yet (new files, copies, replacements)
}

// planSync is the matching table of §12.7. hashes has the content of the files read so far, by
// path. Only files that can decide a question are asked for: a file at a known path that is not
// the recorded one, and a new file with the size of a missing one.
func planSync(ix archiveIndex, w archiveWalk, hashes map[string]string) syncPlan {
	m := newSyncMatcher(ix, w, hashes)
	byIno, byID := map[uint64]int{}, map[string]int{}
	for i, e := range ix.entries {
		byID[e.fileID] = i
		if e.ino != 0 && !m.found[i] {
			byIno[e.ino] = i
		}
	}
	m.take(howRename, func(f archiveFile) (int, bool) {
		i, ok := byIno[f.info.Identity.Ino]
		return i, ok && ix.entries[i].same(f)
	})
	if needHash := m.needHash(); len(needHash) > 0 {
		return syncPlan{needHash: needHash}
	}
	m.take(howCopyDelete, func(f archiveFile) (int, bool) {
		i, ok := byID[hashes[f.rel]]
		return i, ok
	})
	m.settleMissing(w)
	m.plan.added = m.open
	return m.plan
}

// syncMatcher pairs the files found in the archive with the entries of the index.
type syncMatcher struct {
	entries []knownFile
	entryAt map[string]int // path → entry
	hashes  map[string]string
	found   []bool                 // the entries that have their file
	copies  map[string]archiveFile // file_id → a recorded copy that is still there
	open    []archiveFile          // the files without an entry
	plan    syncPlan
}

// newSyncMatcher finds the files that are where the index has them.
func newSyncMatcher(ix archiveIndex, w archiveWalk, hashes map[string]string) *syncMatcher {
	m := &syncMatcher{entries: ix.entries, entryAt: map[string]int{}, hashes: hashes, found: make([]bool, len(ix.entries)), copies: map[string]archiveFile{}}
	for i, e := range ix.entries {
		if e.path != "" {
			m.entryAt[e.path] = i
		}
	}
	for rel := range w.unstable {
		if i, ok := m.entryAt[rel]; ok {
			m.found[i] = true // still being written: looked at in a later pass
		}
	}
	for _, f := range w.files {
		if i, ok := m.entryAt[f.rel]; ok {
			if ix.entries[i].same(f) || hashes[f.rel] == ix.entries[i].fileID {
				m.found[i] = true
				continue
			}
		} else if c, ok := ix.copies[f.rel]; ok && c.same(f) {
			if _, seen := m.copies[c.fileID]; !seen {
				m.copies[c.fileID] = f
			}
			continue
		}
		m.open = append(m.open, f)
	}
	return m
}

// take turns open files into moves of the entries that match finds for them.
func (m *syncMatcher) take(how string, match func(archiveFile) (int, bool)) {
	var rest []archiveFile
	for _, f := range m.open {
		if i, ok := match(f); ok && !m.found[i] {
			m.found[i] = true
			m.plan.moves = append(m.plan.moves, syncMove{entry: m.entries[i], to: f, how: how})
			continue
		}
		rest = append(rest, f)
	}
	m.open = rest
}

// needHash are the open files whose content can decide what became of a missing entry.
func (m *syncMatcher) needHash() []archiveFile {
	sizes, anySize := map[int64]bool{}, false
	for i, e := range m.entries {
		if !m.found[i] {
			sizes[e.size] = true
			anySize = anySize || e.ino == 0 // identity not recorded
		}
	}
	var out []archiveFile
	for _, f := range m.open {
		if _, ok := m.hashes[f.rel]; ok {
			continue
		}
		i, known := m.entryAt[f.rel]
		if (known && !m.found[i]) || anySize || sizes[f.info.Identity.Size] {
			out = append(out, f)
		}
	}
	return out
}

// settleMissing decides about the entries no file was found for: moved to their copy, or removed.
func (m *syncMatcher) settleMissing(w archiveWalk) {
	present := map[string]bool{}
	for _, f := range w.files {
		present[f.rel] = true
	}
	for i, e := range m.entries {
		if m.found[i] {
			continue
		}
		if f, ok := m.copies[e.fileID]; ok { // the original was deleted, the copy stays
			m.plan.moves = append(m.plan.moves, syncMove{entry: e, to: f, how: howCopyDelete})
			continue
		}
		m.plan.removed = append(m.plan.removed, e)
		if !present[e.path] {
			m.plan.missing++
		}
	}
}
