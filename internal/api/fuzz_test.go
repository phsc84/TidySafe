package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/phsc84/tidysafe/internal/wire"
)

// Any body gives a request or an answer in words, and only a single JSON value is a request.
func FuzzReadBody(f *testing.F) {
	f.Add(`{"version":3}`)
	f.Add(`{"values":{"category":"rechnung","issuer":"Muster","date":"2026-11"},"version":1}`)
	f.Add(`{"items":[{"id":"rv-000001","version":1}]}}`)
	f.Fuzz(func(t *testing.T, s string) {
		for _, v := range []any{new(wire.Seen), new(wire.PreviewRequest), new(wire.FileRequest), new(wire.VersionRequest), new(wire.ApproveRequest),
			new(wire.ConfirmRequest), new(wire.RuleRequest), new(wire.EmptyRequest)} {
			err := readBody(httptest.NewRecorder(), httptest.NewRequest("POST", "/v1/x", strings.NewReader(s)), v)
			if err == nil && !json.Valid([]byte(s)) {
				t.Errorf("%T: accepted, but no JSON: %q", v, s)
			}
		}
	})
}
