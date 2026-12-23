package ui

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/phsc84/tidysafe/internal/pipeline"
	"github.com/phsc84/tidysafe/internal/wire"
)

// The API of the native window (SPEC-gui §18.3): JSON for the PC app, never for a browser. The pages
// are in v1_pages.go, the actions in v1_actions.go; both use the builders of the web pages.

const (
	maxRequests  = 4        // at once (§18.3.1)
	maxBodyBytes = 64 << 10 // of a request
	stoppedText  = "Nothing was changed. TidySafe is stopped on the Mac."
	retryText    = "TidySafe cannot read its data right now. Try again in a moment."
)

// v1Handler answers one request; an error becomes the answer of §18.3.4.
type v1Handler func(w http.ResponseWriter, r *http.Request) error

// refusal is an error with its answer.
type refusal struct {
	status int
	body   wire.Error
}

func (e *refusal) Error() string { return e.body.Code + ": " + e.body.Message }

func refuse(status int, code, text string) *refusal {
	return &refusal{status: status, body: wire.Error{Code: code, Message: text}}
}

func badRequest(text string) *refusal {
	return refuse(http.StatusBadRequest, wire.CodeBadRequest, text)
}

// v1 is the handler of every address below /v1/: browsers are refused, then the token is checked,
// then at most maxRequests run at once.
func (s *Server) v1() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, h v1Handler) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if err := h(w, r); err != nil {
				s.refused(w, r, err)
			}
		})
	}
	handle("/", func(http.ResponseWriter, *http.Request) error {
		return refuse(http.StatusNotFound, wire.CodeNotFound, "There is nothing at this address.")
	})
	s.v1Pages(handle)
	s.v1Actions(handle)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fromBrowser(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !s.b.View().Policy.UI.API.Enabled { // until every PC has its own token (M6 6.9)
			w.WriteHeader(http.StatusUnauthorized)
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
		select {
		case s.busy <- struct{}{}:
			defer func() { <-s.busy }()
		case <-r.Context().Done():
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// fromBrowser: the app never sends one of these headers, a browser at least one with every request
// a page of somebody else can make (§18.3.1).
func fromBrowser(r *http.Request) bool {
	for name := range r.Header {
		if name == "Origin" || name == "Cookie" || strings.HasPrefix(name, "Sec-Fetch-") {
			return true
		}
	}
	return false
}

// answer sends a page or the result of an action in its envelope.
func answer[T any](s *Server, w http.ResponseWriter, page T) error {
	return sendJSON(w, http.StatusOK, wire.Envelope[T]{API: wire.API, Shell: s.shell(), Page: page})
}

func sendJSON(w http.ResponseWriter, status int, v any) error {
	var buf bytes.Buffer // complete or an error, never half an answer
	if err := json.NewEncoder(&buf).Encode(v); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
	return nil
}

// refused sends the answer of an error.
func (s *Server) refused(w http.ResponseWriter, r *http.Request, err error) {
	var no *refusal
	if !errors.As(err, &no) {
		no = s.refusalOf(err)
	}
	if no.status >= http.StatusInternalServerError {
		s.log.Warn("request not answered", "path", r.URL.Path, "error", err.Error())
	}
	sendJSON(w, no.status, wire.Failure{API: wire.API, Error: no.body})
}

// readError is the answer when a page cannot be read.
func readError(err error, notFound string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return refuse(http.StatusNotFound, wire.CodeNotFound, notFound)
	}
	return &refusal{status: http.StatusServiceUnavailable, body: wire.Error{Code: wire.CodeUnavailable, Message: retryText}}
}

// refusalOf turns the error of a command into its answer.
func (s *Server) refusalOf(err error) *refusal {
	status, text, fields := s.explain(err)
	code := map[int]string{http.StatusUnprocessableEntity: wire.CodeFields, http.StatusGatewayTimeout: wire.CodePending, http.StatusConflict: wire.CodeConflict,
		http.StatusLocked: wire.CodeStopped, http.StatusNotFound: wire.CodeNotFound, http.StatusServiceUnavailable: wire.CodeBusy}[status]
	switch code {
	case "":
		code = wire.CodeInternal
	case wire.CodeStopped:
		text = stoppedText
	case wire.CodePending:
		text = "TidySafe is still working on it."
	}
	return &refusal{status: status, body: wire.Error{Code: code, Message: text, Fields: wireFields(fields)}}
}

// fieldNames: the names of the window for the fields of the pipeline.
var fieldNames = map[string]string{"issuer": "sender", "dir": "folder", "name": "file", "priority": "order"}

func wireFields(errs pipeline.FieldErrors) map[string]string {
	if len(errs) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, v := range errs {
		if n, ok := fieldNames[k]; ok {
			k = n
		}
		out[k] = v
	}
	return out
}

// readBody reads the request strictly: one JSON value without unknown fields (§18.3.1).
func readBody(w http.ResponseWriter, r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return badRequest("The request could not be read.")
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return badRequest("The request has more than one value.")
	}
	return nil
}

// commandContext is how long an action may wait for the worker (§5.2).
func commandContext(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(r.Context(), commandTimeout)
}

// shell is what stands around every page (§18.4).
func (s *Server) shell() wire.Shell {
	v := s.b.View()
	out := wire.Shell{Mode: v.Policy.Runtime.Mode, ModeText: modeBadges[v.Policy.Runtime.Mode][2], Version: s.version, Refresh: v.Policy.UI.Since.RefreshSeconds}
	if text, why, code := stopped(v); text != "" {
		out.Stopped = &wire.Stop{Text: text, Why: strings.TrimSpace(why + " Resume on the Mac with tidysafe resume."), Code: code}
	}
	out.Waiting, out.New = s.counts(v)
	s.b.Read(func(db *sql.DB) error {
		return db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM events`).Scan(&out.Tail)
	})
	return out
}

// noTime is the time http.ServeContent gets: a document has no date of its own here.
var noTime time.Time
