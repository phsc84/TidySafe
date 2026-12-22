package llm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
)

type limitedReader struct {
	r io.Reader
	n int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, errors.New("response too large")
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

// ---------------------------------------------------------------------------
// Ollama native API (/api/tags, /api/chat). Reports a model digest.
// ---------------------------------------------------------------------------

type ollama struct {
	base string
	cfg  Config
	hc   *http.Client
}

func (o *ollama) Info(ctx context.Context) (ModelInfo, error) {
	var tags struct {
		Models []struct {
			Name   string `json:"name"`
			Model  string `json:"model"`
			Digest string `json:"digest"`
			// Set for a cloud model, also under a name of the user's own.
			RemoteHost  string `json:"remote_host"`
			RemoteModel string `json:"remote_model"`
		} `json:"models"`
	}
	if err := doJSON(ctx, o.hc, http.MethodGet, o.base+"/api/tags", nil, &tags); err != nil {
		return ModelInfo{}, err
	}
	for _, m := range tags.Models {
		if m.Name == o.cfg.Model || m.Model == o.cfg.Model {
			if m.RemoteHost != "" || m.RemoteModel != "" {
				return ModelInfo{}, fmt.Errorf("%w: %w: %s", ErrUnavailable, ErrCloudModel, o.cfg.Model)
			}
			d := m.Digest
			if o.cfg.ModelDigest != "" {
				if d != "" && d != o.cfg.ModelDigest {
					return ModelInfo{}, fmt.Errorf("%w: %s has %s, pinned is %s", ErrDigest, o.cfg.Model, d, o.cfg.ModelDigest)
				}
				d = o.cfg.ModelDigest
			}
			return ModelInfo{Provider: ProviderOllama, Model: o.cfg.Model, Digest: d}, nil
		}
	}
	return ModelInfo{}, fmt.Errorf("%w: model %q not present (ollama pull %s)", ErrUnavailable, o.cfg.Model, o.cfg.Model)
}

func (o *ollama) Complete(ctx context.Context, req Request) (Response, error) {
	// The model may have been replaced since the last health probe: look before the document is sent.
	if _, err := o.Info(ctx); err != nil {
		return Response{}, err
	}
	options := map[string]any{"temperature": req.Temperature, "seed": req.Seed}
	if req.NumCtx > 0 {
		options["num_ctx"] = req.NumCtx
	}
	if req.MaxTokens > 0 {
		options["num_predict"] = req.MaxTokens
	}
	body := map[string]any{
		"model":      o.cfg.Model,
		"stream":     false,
		"keep_alive": "10m",
		"format":     req.Schema,
		"options":    options,
		"logprobs":   true, "top_logprobs": 20, // the measured confidence (C126)
		"messages": []map[string]string{
			{"role": "system", "content": req.System},
			{"role": "user", "content": req.User},
		},
	}
	if o.cfg.DisableThinking {
		body["think"] = false
	}
	var out struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
		Done            bool   `json:"done"`
		DoneReason      string `json:"done_reason"`
		PromptEvalCount int    `json:"prompt_eval_count"`
		Logprobs        []struct {
			Token string `json:"token"`
			Top   []struct {
				Token   string  `json:"token"`
				Logprob float64 `json:"logprob"`
			} `json:"top_logprobs"`
		} `json:"logprobs"`
	}
	if err := doJSON(ctx, o.hc, http.MethodPost, o.base+"/api/chat", body, &out); err != nil {
		return Response{}, err
	}
	complete := out.Done && (out.DoneReason == "" || out.DoneReason == "stop")
	res := Response{Content: out.Message.Content, PromptTokens: out.PromptEvalCount, Complete: complete}
	for _, l := range out.Logprobs {
		t := Token{Text: l.Token}
		for _, a := range l.Top {
			t.Top = append(t.Top, TokenProb{Text: a.Token, LogProb: a.Logprob})
		}
		res.Tokens = append(res.Tokens, t)
	}
	return res, nil
}

// ---------------------------------------------------------------------------
// OpenAI-compatible Chat Completions (/v1/models, /v1/chat/completions).
// Works with LM Studio, llama.cpp llama-server, mlx_lm.server, vLLM and Ollama's /v1.
// These servers do not report a digest; pin one in policy (model_digest) if needed.
// ---------------------------------------------------------------------------

type openAICompat struct {
	base string
	cfg  Config
	hc   *http.Client
}

func (o *openAICompat) Info(ctx context.Context) (ModelInfo, error) {
	var models struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := doJSON(ctx, o.hc, http.MethodGet, o.base+"/v1/models", nil, &models); err != nil {
		return ModelInfo{}, err
	}
	for _, m := range models.Data {
		if m.ID == o.cfg.Model {
			return ModelInfo{Provider: ProviderOpenAICompat, Model: o.cfg.Model, Digest: o.cfg.ModelDigest}, nil
		}
	}
	return ModelInfo{}, fmt.Errorf("%w: model %q not served by %s", ErrUnavailable, o.cfg.Model, o.base)
}

func (o *openAICompat) Complete(ctx context.Context, req Request) (Response, error) {
	body := map[string]any{
		"model":       o.cfg.Model,
		"stream":      false,
		"temperature": req.Temperature,
		"seed":        req.Seed,
		"messages": []map[string]string{
			{"role": "system", "content": req.System},
			{"role": "user", "content": req.User},
		},
		"response_format": map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "classification",
				"strict": true,
				"schema": req.Schema,
			},
		},
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens int `json:"prompt_tokens"`
		} `json:"usage"`
	}
	if err := doJSON(ctx, o.hc, http.MethodPost, o.base+"/v1/chat/completions", body, &out); err != nil {
		return Response{}, err
	}
	if len(out.Choices) == 0 {
		return Response{}, nil // Complete=false → invalid output
	}
	c := out.Choices[0]
	return Response{Content: c.Message.Content, PromptTokens: out.Usage.PromptTokens, Complete: c.FinishReason == "stop"}, nil
}
