package api

import (
	"database/sql"
	"errors"
	"net/url"
	"strconv"

	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

// The summary for the notifier (§20.7.3). It never names a document.

const maxSummaryRange = 100_000

// errRange: after is no number, or beyond the journal.
var errRange = errors.New("after must be a number within the journal")

// loadSummary counts what happened after a journal number, without naming a document (§20.7.3).
func (s *Server) loadSummary(q url.Values) (wire.Summary, error) {
	v := s.b.View()
	out := wire.Summary{API: wire.API, Mode: v.Policy.Runtime.Mode, Halted: v.Halted != nil, Version: s.version, Attention: []wire.SummaryAttention{}}
	after, perr := strconv.ParseInt(q.Get("after"), 10, 64)
	if q.Has("after") && (perr != nil || after < 0) {
		return out, errRange
	}
	return out, s.b.Read(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM events`).Scan(&out.Tail); err != nil {
			return err
		}
		if !q.Has("after") {
			after = out.Tail
		}
		if after > out.Tail {
			return errRange
		}
		if out.Tail-after > maxSummaryRange {
			after, out.Capped = out.Tail-maxSummaryRange, true
		}
		out.After = after
		counts, err := pipeline.CountRange(db, out.Mode, after, out.Tail)
		if err != nil {
			return err
		}
		out.Counts = wire.Counts(counts)
		return each(db, `SELECT kind, severity, since FROM attention ORDER BY kind`, func(rows *sql.Rows) error {
			var a wire.SummaryAttention
			err := rows.Scan(&a.Kind, &a.Severity, &a.Since)
			a.Count = v.Counts[a.Kind]
			out.Attention = append(out.Attention, a)
			return err
		})
	})
}
