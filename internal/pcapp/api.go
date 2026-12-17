package pcapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"
)

// Answers of the daemon the poller and the anchor check branch on (§20.5, §20.7.4).
var (
	ErrTokenRejected = errors.New("the API token was rejected (HTTP 401)")
	ErrRateLimited   = errors.New("rate limited (HTTP 429)")
	ErrNoRecord      = errors.New("no such journal record (HTTP 404)")
	ErrUnavailable   = errors.New("the daemon cannot answer now (HTTP 503)")
	// errBadRange: after is beyond the journal's tail (HTTP 400), e.g. after a restore.
	errBadRange = errors.New("after is beyond the journal (HTTP 400)")
)

// Summary is the answer of GET /api/summary (§20.7.3). It has counts and kinds only.
type Summary struct {
	V         int         `json:"v"`
	Tail      int64       `json:"tail_seq"`
	After     int64       `json:"after"`
	Mode      string      `json:"mode"`
	Halted    bool        `json:"halted"`
	Capped    bool        `json:"capped"`
	Version   string      `json:"version"`
	Counts    Counts      `json:"counts"`
	Attention []Attention `json:"attention"`
}

// Counts of notable events in the range (§20.7.3). The PC app has its own copy of the shape: it
// imports no daemon package (I17).
type Counts struct {
	FiledRule    int `json:"filed_rule"`
	FiledArchive int `json:"filed_archive"`
	FiledLLM     int `json:"filed_llm"`
	FiledUser    int `json:"filed_user"`
	Review       int `json:"review"`
	Duplicate    int `json:"duplicate"`
	Ingested     int `json:"ingested"`
	RulesCreated int `json:"rules_created"`
	Errors       int `json:"errors"`
}

// Filed is the number of filed documents.
func (c Counts) Filed() int { return c.FiledRule + c.FiledArchive + c.FiledLLM + c.FiledUser }

// Add returns the sum of c and d.
func (c Counts) Add(d Counts) Counts {
	return Counts{c.FiledRule + d.FiledRule, c.FiledArchive + d.FiledArchive, c.FiledLLM + d.FiledLLM,
		c.FiledUser + d.FiledUser, c.Review + d.Review, c.Duplicate + d.Duplicate, c.Ingested + d.Ingested,
		c.RulesCreated + d.RulesCreated, c.Errors + d.Errors}
}

// Zero reports whether nothing is counted.
func (c Counts) Zero() bool { return c == Counts{} }

// Attention is one active attention item (§19.3).
type Attention struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"`
	Count    int    `json:"count"`
	Since    string `json:"since"`
}

// Anchor is the answer of GET /anchor (§20.5).
type Anchor struct {
	Seq  int64  `json:"seq"`
	Hash string `json:"hash"`
	TS   string `json:"ts"`
}

// API talks to the UI through one SSH connection; each connection gets its own transport
// (§20.4.3). Requests carry Host: 127.0.0.1:<ui port>.
type API struct {
	base  string
	token string
	tr    *http.Transport
	c     *http.Client
}

// NewAPI returns a client that dials through conn.
func NewAPI(conn Conn, uiAddr, token string) *API {
	tr := &http.Transport{
		DialContext:     func(ctx context.Context, _, _ string) (net.Conn, error) { return conn.DialUI(ctx) },
		Proxy:           nil, // never a proxy: the only peer is the tunnel (I17)
		MaxIdleConns:    2,
		IdleConnTimeout: 60 * time.Second,
	}
	return &API{base: "http://" + uiAddr, token: token, tr: tr, c: &http.Client{
		Transport:     tr,
		Timeout:       20 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Close drops idle connections.
func (a *API) Close() { a.tr.CloseIdleConnections() }

func (a *API) get(ctx context.Context, path string, auth bool, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base+path, nil)
	if err != nil {
		return err
	}
	if auth {
		req.Header.Set("Authorization", "Bearer "+a.token)
	}
	resp, err := a.c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body := io.LimitReader(resp.Body, 1<<20)
	switch resp.StatusCode {
	case http.StatusOK:
		return json.NewDecoder(body).Decode(v)
	case http.StatusUnauthorized:
		return ErrTokenRejected
	case http.StatusTooManyRequests:
		return ErrRateLimited
	case http.StatusNotFound:
		return ErrNoRecord
	case http.StatusServiceUnavailable:
		return ErrUnavailable
	case http.StatusBadRequest:
		return errBadRange
	}
	return fmt.Errorf("HTTP %d", resp.StatusCode)
}

// Summary asks for the counts after seq after; nil asks without after (first run, §20.7.4).
func (a *API) Summary(ctx context.Context, after *int64) (Summary, error) {
	path := "/api/summary"
	if after != nil {
		path += "?after=" + strconv.FormatInt(*after, 10)
	}
	var s Summary
	err := a.get(ctx, path, true, &s)
	return s, err
}

// Anchor returns the anchor at seq, or the tail for seq 0.
func (a *API) Anchor(ctx context.Context, seq int64) (Anchor, error) {
	path := "/anchor"
	if seq > 0 {
		path += "?seq=" + strconv.FormatInt(seq, 10)
	}
	var an Anchor
	err := a.get(ctx, path, false, &an)
	return an, err
}
