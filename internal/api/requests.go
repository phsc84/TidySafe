package api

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

// The API of the native window (SPEC-gui §18.3). The pages are in pages.go, the actions
// in actions.go.

const (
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

// v1 is the handler of every address but /healthz: the token is checked, then at most maxRequests of
// this PC run at once.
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
		token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		pc, err := s.tokens.check(r.Context(), token)
		if err != nil && r.Context().Err() == nil {
			s.log.Error("cannot check the token", "error", err.Error())
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if pc == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), pcKey{}, pc))
		busy := s.busy.pc(pc)
		select {
		case busy <- struct{}{}:
			defer func() { <-busy }()
		case <-r.Context().Done():
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// answer sends a page or the result of an action in its envelope.
func answer[T any](s *Server, w http.ResponseWriter, page T) error {
	shell, err := s.shell()
	if err != nil {
		if _, done := any(page).(wire.Done); !done {
			return readError(err, "")
		}
		s.log.Warn("counts not read", "error", err.Error()) // the action is done: say so all the same
	}
	return sendJSON(w, http.StatusOK, wire.Envelope[T]{API: wire.API, Shell: shell, Page: page})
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

// readError is the answer when a page cannot be read. notFound is "" for a page that always exists: then
// a missing row is an error of TidySafe, not of the address.
func readError(err error, notFound string) error {
	if no := (*refusal)(nil); errors.As(err, &no) {
		return no
	}
	if errors.Is(err, sql.ErrNoRows) && notFound != "" {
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
func (s *Server) shell() (wire.Shell, error) {
	v := s.b.View()
	out := wire.Shell{Mode: v.Policy.Runtime.Mode, ModeText: modeTexts[v.Policy.Runtime.Mode], Version: s.version, Refresh: v.Policy.UI.Since.RefreshSeconds}
	if text, why, code := stopped(v); text != "" {
		out.Stopped = &wire.Stop{Text: text, Why: strings.TrimSpace(why + " Resume on the Mac with tidysafe resume."), Code: code}
	}
	var err error
	if out.Waiting, out.New, err = s.counts(v); err != nil {
		return out, err
	}
	err = s.b.Read(func(db *sql.DB) error {
		return db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM events`).Scan(&out.Tail)
	})
	if errors.Is(err, pipeline.ErrNoIndex) {
		err = nil
	}
	return out, err
}

// noTime is the time http.ServeContent gets: a document has no date of its own here.
var noTime time.Time
