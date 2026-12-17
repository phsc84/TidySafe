package ui

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// What the PC app asks for (§18.2): the journal anchor (§20.5), the summary for the notifier
// (§20.7.3) and the manifest of the app window (§20.7.1). None of it names a document.

const (
	anchorsPerMinute = 10
	maxSummaryRange  = 100_000
)

// limiter allows n requests within a time span.
type limiter struct {
	mu   sync.Mutex
	clk  clock.Clock
	per  time.Duration
	past []time.Time
}

func (l *limiter) allow(n int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clk.Now()
	for len(l.past) > 0 && now.Sub(l.past[0]) >= l.per {
		l.past = l.past[1:]
	}
	if len(l.past) >= n {
		return false
	}
	l.past = append(l.past, now)
	return true
}

func writeJSON(w http.ResponseWriter, kind string, v any) {
	w.Header().Set("Content-Type", kind)
	json.NewEncoder(w).Encode(v)
}

func (s *Server) anchor(w http.ResponseWriter, r *http.Request) {
	if !s.anchors.allow(anchorsPerMinute) {
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	var seq int64
	if q := r.URL.Query().Get("seq"); q != "" {
		var err error
		if seq, err = strconv.ParseInt(q, 10, 64); err != nil || seq < 1 {
			http.Error(w, "seq must be a positive number", http.StatusBadRequest)
			return
		}
	}
	n, hash, ts, err := s.b.AnchorAt(seq)
	switch {
	case errors.Is(err, pipeline.ErrNoRecord):
		http.Error(w, "no such record", http.StatusNotFound)
	case err != nil:
		s.log.Error("anchor not read", "error", err.Error())
		http.Error(w, "the journal cannot be read", http.StatusServiceUnavailable)
	default:
		writeJSON(w, "application/json", map[string]any{"seq": n, "hash": hash, "ts": ts})
	}
}

type summaryAttention struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Count    int    `json:"count"`
	Since    string `json:"since"`
}

// summary answers the notifier. It accepts the API token only, never the UI password (§18.3).
func (s *Server) summary(w http.ResponseWriter, r *http.Request) {
	v := s.b.View()
	if !v.Policy.UI.API.Enabled {
		http.NotFound(w, r)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if ok {
		var err error
		if ok, err = s.token.check(r.Context(), "", "", token); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if !s.summaries.allow(v.Policy.UI.API.RateLimitPerHour) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	out := struct {
		V         int                  `json:"v"`
		Tail      int64                `json:"tail_seq"`
		After     int64                `json:"after"`
		Mode      string               `json:"mode"`
		Halted    bool                 `json:"halted"`
		Capped    bool                 `json:"capped,omitempty"`
		Version   string               `json:"version"`
		Counts    pipeline.RangeCounts `json:"counts"`
		Attention []summaryAttention   `json:"attention"`
	}{V: 1, Mode: v.Policy.Runtime.Mode, Halted: v.Halted != nil, Version: s.version, Attention: []summaryAttention{}}
	q := r.URL.Query()
	after, perr := strconv.ParseInt(q.Get("after"), 10, 64)
	if q.Has("after") && (perr != nil || after < 0) {
		http.Error(w, "after must be a number", http.StatusBadRequest)
		return
	}
	bad := errors.New("after is beyond the journal")
	err := s.b.Read(func(db *sql.DB) error {
		if err := db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM events`).Scan(&out.Tail); err != nil {
			return err
		}
		if !q.Has("after") {
			after = out.Tail
		}
		if after > out.Tail {
			return bad
		}
		if out.Tail-after > maxSummaryRange {
			after, out.Capped = out.Tail-maxSummaryRange, true
		}
		out.After = after
		var err error
		if out.Counts, err = pipeline.CountRange(db, out.Mode, after, out.Tail); err != nil {
			return err
		}
		return each(db, `SELECT kind, severity, since FROM attention ORDER BY kind`, func(rows *sql.Rows) error {
			var a summaryAttention
			err := rows.Scan(&a.Kind, &a.Severity, &a.Since)
			a.Count = v.Counts[a.Kind]
			out.Attention = append(out.Attention, a)
			return err
		})
	})
	switch {
	case errors.Is(err, bad):
		http.Error(w, bad.Error(), http.StatusBadRequest)
	case err != nil:
		w.WriteHeader(http.StatusServiceUnavailable)
	default:
		writeJSON(w, "application/json", out)
	}
}

func (s *Server) manifest(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, "application/manifest+json", map[string]any{"name": "TidySafe", "short_name": "TidySafe", "start_url": "/since", "scope": "/",
		"display": "standalone", "background_color": "#FFFFFF", "theme_color": "#0F6CBD",
		"icons": []map[string]string{{"src": s.urls["icon.svg"], "sizes": "any", "type": "image/svg+xml", "purpose": "any"}}})
}
