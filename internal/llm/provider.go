// Package llm proposes document classifications using a local language model.
//
// The package is model- and host-agnostic: Provider abstracts the model server, with one
// implementation per API dialect (ollama.go, openai.go). Nothing outside this package knows
// which backend is in use. Switching model or host is a policy change (SPEC §10.2).
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ErrUnavailable means the model server could not be reached, answered with an error status,
// timed out, or does not have the configured model. The pipeline defers (SPEC §10.6 row 19).
var ErrUnavailable = errors.New("llm unavailable")

// ErrTimeout says that the server answers, but not within the time limit. It is an ErrUnavailable, too.
var ErrTimeout = fmt.Errorf("%w: timeout", ErrUnavailable)

// ErrDigest says that the server has another model under this name than the pinned one (S11). It is an
// ErrUnavailable, too: no document goes to a model the user did not choose.
var ErrDigest = fmt.Errorf("%w: model digest does not match the pin", ErrUnavailable)

// ErrCloudModel says that the model runs on the servers of its provider, not on this Mac (G3, I11).
var ErrCloudModel = errors.New("llm: cloud model; documents must not leave this Mac")

// IsCloudModel reports whether a model name is one of Ollama's cloud models ("…:cloud",
// "…-cloud"). The local server passes their requests on to ollama.com, so a loopback endpoint
// alone does not keep a document on the Mac.
func IsCloudModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.HasSuffix(m, ":cloud") || strings.HasSuffix(m, "-cloud")
}

// Provider names accepted in policy.yaml (classification.llm.provider).
const (
	ProviderOllama       = "ollama"
	ProviderOpenAICompat = "openai_compat"
)

// ModelInfo identifies the model actually served. Digest is empty when the backend does not
// report one and no pin is configured.
type ModelInfo struct {
	Provider string
	Model    string
	Digest   string
}

// Request is a single structured-output completion.
type Request struct {
	System      string
	User        string
	Schema      json.RawMessage // JSON schema the output must follow
	Temperature float64
	Seed        int
	NumCtx      int // context window (Ollama only; ignored by openai_compat)
	MaxTokens   int // 0 = backend default
}

// Response is the raw model answer.
type Response struct {
	Content      string
	PromptTokens int     // 0 if unknown
	Complete     bool    // false if generation was cut off (length limit etc.)
	Tokens       []Token // with their alternatives; nil if the server does not report them (C126)
}

// Provider is a model server.
type Provider interface {
	// Info checks that the server is reachable and serves the configured model.
	Info(ctx context.Context) (ModelInfo, error)
	// Complete runs one structured-output chat completion.
	Complete(ctx context.Context, req Request) (Response, error)
}

// Config selects and configures a provider.
type Config struct {
	Provider        string
	Endpoint        string // base URL, MUST be loopback (I11)
	Model           string
	ModelDigest     string // optional pin; overrides an unknown backend digest
	DisableThinking bool   // ollama: send think=false
	Timeout         time.Duration
}

// New validates cfg and returns the matching provider.
func New(cfg Config) (Provider, error) {
	base, err := CheckLoopback(cfg.Endpoint)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, errors.New("llm: model is empty")
	}
	if IsCloudModel(cfg.Model) {
		return nil, fmt.Errorf("%w: %s", ErrCloudModel, cfg.Model)
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 120 * time.Second
	}
	hc := newHTTPClient(cfg.Timeout)
	switch cfg.Provider {
	case ProviderOllama, "":
		return &ollama{base: base, cfg: cfg, hc: hc}, nil
	case ProviderOpenAICompat:
		return &openAICompat{base: strings.TrimSuffix(base, "/v1"), cfg: cfg, hc: hc}, nil
	default:
		return nil, fmt.Errorf("llm: unknown provider %q (want %s or %s)", cfg.Provider, ProviderOllama, ProviderOpenAICompat)
	}
}

// CheckLoopback validates an endpoint URL and returns it without a trailing slash.
// The host must be a loopback IP literal or "localhost" (SPEC §7.1, I11).
func CheckLoopback(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("llm: endpoint: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("llm: endpoint scheme must be http or https, got %q", u.Scheme)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("llm: endpoint must not contain credentials, query or fragment")
	}
	host := u.Hostname()
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return "", fmt.Errorf("llm: endpoint host %q is not loopback", host)
		}
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// newHTTPClient never uses proxy environment variables and never follows redirects,
// so requests cannot leave the loopback interface (I11).
func newHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			MaxIdleConns:        2,
			IdleConnTimeout:     90 * time.Second,
			DisableCompression:  true,
			TLSHandshakeTimeout: 5 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// maxResponseBytes caps any model server response.
const maxResponseBytes = 4 << 20

// doJSON sends a JSON request and decodes a JSON response into out.
// Transport errors and non-2xx statuses are reported as ErrUnavailable.
func doJSON(ctx context.Context, hc *http.Client, method, url string, body, out any) error {
	var rd *strings.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = strings.NewReader(string(b))
	} else {
		rd = strings.NewReader("")
	}
	req, err := http.NewRequestWithContext(ctx, method, url, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() && ctx.Err() == nil {
			return fmt.Errorf("%w: %v", ErrTimeout, err)
		}
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	lr := &limitedReader{r: resp.Body, n: maxResponseBytes}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg := make([]byte, 512)
		n, _ := lr.Read(msg)
		return fmt.Errorf("%w: %s %s: HTTP %d: %s", ErrUnavailable, method, url, resp.StatusCode, strings.TrimSpace(string(msg[:n])))
	}
	if err := json.NewDecoder(lr).Decode(out); err != nil {
		return fmt.Errorf("%w: decode response: %v", ErrUnavailable, err)
	}
	return nil
}
