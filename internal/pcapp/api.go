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

	"github.com/phsc84/tidysafe/internal/wire"
)

// Answers of the daemon the poller and the anchor check branch on (§20.5, §20.7.4).
var (
	ErrTokenRejected = errors.New("the token of this PC was rejected (HTTP 401)")
	ErrNoRecord      = errors.New("no such journal record (HTTP 404)")
	ErrUnavailable   = errors.New("the daemon cannot answer now (HTTP 503)")
	// errBadRange: after is beyond the journal's tail (HTTP 400), e.g. after a restore.
	errBadRange = errors.New("after is beyond the journal (HTTP 400)")
)

// filed is the number of filed documents.
func filed(c wire.Counts) int { return c.FiledRule + c.FiledArchive + c.FiledLLM + c.FiledUser }

// sum adds up the counts of two ranges.
func sum(c, d wire.Counts) wire.Counts {
	return wire.Counts{FiledRule: c.FiledRule + d.FiledRule, FiledArchive: c.FiledArchive + d.FiledArchive, FiledLLM: c.FiledLLM + d.FiledLLM,
		FiledUser: c.FiledUser + d.FiledUser, Review: c.Review + d.Review, Duplicate: c.Duplicate + d.Duplicate, Ingested: c.Ingested + d.Ingested,
		RulesCreated: c.RulesCreated + d.RulesCreated, Errors: c.Errors + d.Errors}
}

// API is what the poller and the anchor check ask, one request at a time, through one SSH connection;
// each connection gets its own transport (§20.4.3). The window has its Client.
type API struct {
	base  string
	token func() string
	tr    *http.Transport
	c     *http.Client
}

// NewAPI returns a client that dials through conn.
func NewAPI(conn Conn, uiAddr string, token func() string) *API {
	tr := &http.Transport{
		DialContext:     func(ctx context.Context, _, _ string) (net.Conn, error) { return conn.DialUI(ctx) },
		Proxy:           nil, // never a proxy: the only peer is the tunnel (I17)
		MaxConnsPerHost: 1,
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

func (a *API) get(ctx context.Context, path string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.token())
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
		return unauthorized(resp)
	case http.StatusNotFound:
		return ErrNoRecord
	case http.StatusServiceUnavailable:
		return ErrUnavailable
	case http.StatusBadRequest:
		return errBadRange
	}
	return fmt.Errorf("HTTP %d", resp.StatusCode)
}

// unauthorized tells a refused token from a Mac before C137: that one asked for the password of its web
// pages, the API never asks for anything.
func unauthorized(resp *http.Response) error {
	if resp.Header.Get("WWW-Authenticate") != "" {
		return ErrMacOlder
	}
	return ErrTokenRejected
}

// Summary asks for the counts after seq after; nil asks without after (first run, §20.7.4).
func (a *API) Summary(ctx context.Context, after *int64) (wire.Summary, error) {
	path := "/v1/summary"
	if after != nil {
		path += "?after=" + strconv.FormatInt(*after, 10)
	}
	var s wire.Summary
	err := a.get(ctx, path, &s)
	if errors.Is(err, ErrNoRecord) {
		err = ErrMacOlder // no such address
	}
	return s, err
}

// Anchor returns the anchor at seq, or the tail for seq 0.
func (a *API) Anchor(ctx context.Context, seq int64) (wire.Anchor, error) {
	path := "/v1/anchor"
	if seq > 0 {
		path += "?seq=" + strconv.FormatInt(seq, 10)
	}
	var an wire.Anchor
	err := a.get(ctx, path, &an)
	return an, err
}
