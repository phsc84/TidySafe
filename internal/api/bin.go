package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/journal"
	"github.com/phsc84/tidysafe/internal/wire"
)

// The bin (C144, §18.6.7): what the user deleted or moved back, until it is removed for good. Inside
// TidySafe it is the trash of §12.8; the window says bin, because the Mac has a Trash of its own.

func (s *Server) v1Bin(w http.ResponseWriter, r *http.Request) error {
	p := s.b.View().Policy
	show := masker(p, url.Values{})
	dry := p.Runtime.Mode == config.ModeDryRun
	out := wire.Bin{Rows: []wire.BinRow{}}
	err := s.b.Read(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT COUNT(*), COALESCE(MIN(seq), 0), COALESCE(MAX(seq), 0) FROM trash`).Scan(&out.At.Total, &out.From, &out.UpTo); err != nil {
			return err
		}
		n, _ := strconv.Atoi(r.URL.Query().Get("page"))
		out.At.Pages = pagesOf(out.At.Total, listPageSize)
		out.At.Page = min(max(n, 1), out.At.Pages)
		return each(db, `SELECT t.seq, t.file_id, COALESCE(f.original_name, ''), t.at, t.why, COALESCE(f.last_seq, 0),
			COALESCE(f.root = 'trash' AND f.rel_path = t.rel_path, 0) FROM trash t LEFT JOIN files f ON f.file_id = t.file_id
			ORDER BY t.seq DESC LIMIT ? OFFSET ?`, func(rows *sql.Rows) error {
			var b wire.BinRow
			var at, why string
			if err := rows.Scan(&b.Key, &b.FileID, &b.Name, &at, &why, &b.Version, &b.CanRestore); err != nil {
				return err
			}
			b.Name, b.Time, b.CanRestore = show(b.Name), localTime(at, p.Location), b.CanRestore && !dry
			b.Why = map[string]string{"delete": "Deleted", "return": "Moved to Downloads"}[why]
			if t, err := time.Parse(journal.TimeLayout, at); err == nil {
				b.Until = trashEnd(t, p.Location)
			}
			out.Rows = append(out.Rows, b)
			return nil
		}, listPageSize, (out.At.Page-1)*listPageSize)
	})
	if err != nil {
		return readError(err, "")
	}
	out.CanEmpty = out.At.Total > 0 && !dry
	return answer(s, w, out)
}

func (s *Server) v1EmptyBin(w http.ResponseWriter, r *http.Request) error {
	var req wire.EmptyRequest
	if err := readBody(w, r, &req); err != nil {
		return err
	}
	ctx, cancel := commandContext(r)
	defer cancel()
	res, err := s.b.EmptyTrash(ctx, req.UpTo, actorOf(r))
	if err != nil && (res.Removed == 0 || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) {
		return err
	}
	d := wire.Done{Message: "The bin was emptied. " + documents(res.Removed) + " removed for good.", Tone: wire.ToneOK}
	switch {
	case err != nil:
		d.Message, d.Tone = documents(res.Removed)+" removed for good. Then TidySafe had to stop; the others are still in the bin.", wire.ToneWarning
	case res.Kept > 0:
		d.Message, d.Tone = documents(res.Removed)+" removed for good. "+strconv.Itoa(res.Kept)+" stayed in the bin, because the file there has changed or could not be removed.", wire.ToneWarning
	}
	return answer(s, w, d)
}

func documents(n int) string {
	if n == 1 {
		return "1 document was"
	}
	return fmt.Sprintf("%d documents were", n)
}
