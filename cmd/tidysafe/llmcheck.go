package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/llm"
	"github.com/phsc84/tidysafe/internal/pipeline"
)

// cmdLLMCheck tests a model server before the pipeline uses it (development helper, §17.2): it
// checks that the model is served, then classifies a text file or a built-in synthetic sample.
// Categories and LLM settings come from --policy if given, else from the embedded example policy
// (App. C); explicit flags override the policy.
func cmdLLMCheck(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("llm-check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	policyPath := fs.String("policy", "", "policy file (default: the example policy, App. C)")
	provider := fs.String("provider", "", "ollama | openai_compat (default from the policy)")
	endpoint := fs.String("endpoint", "", "model server base URL, loopback only (default from the policy)")
	model := fs.String("model", "", "model name as known to the server (default from the policy)")
	think := fs.Bool("disable-thinking", true, "ollama: send think=false (default from the policy)")
	numCtx := fs.Int("num-ctx", 0, "context window (default from the policy)")
	file := fs.String("file", "", "UTF-8 text file with document text (default: synthetic sample)")
	timeout := fs.Duration("timeout", 0, "request timeout (default from the policy)")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		fmt.Fprintln(stderr, "usage: tidysafe llm-check [--policy PATH] [--provider P] [--endpoint URL] [--model NAME] [--file TEXT]")
		return exitUsage
	}
	fail := func(code int, err error) int {
		fmt.Fprintf(stderr, "tidysafe llm-check: %v\n", err)
		return code
	}
	p, err := checkPolicy(*policyPath)
	if err != nil {
		return fail(exitError, err)
	}
	l := p.Classification.LLM
	named := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "provider":
			l.Provider = *provider
		case "endpoint":
			l.Endpoint = *endpoint
		case "model":
			l.Model, named = *model, true
		case "disable-thinking":
			l.DisableThinking = *think
		case "num-ctx":
			l.NumCtx = *numCtx
		case "timeout":
			l.Timeout = config.Duration(*timeout)
		}
	})
	if *policyPath == "" && !named {
		return fail(exitUsage, errors.New("--model is required without --policy (the example policy names no real model)"))
	}

	prov, err := llm.New(llm.Config{Provider: l.Provider, Endpoint: l.Endpoint, Model: l.Model,
		ModelDigest: l.ModelDigest, DisableThinking: l.DisableThinking, Timeout: l.Timeout.D()})
	if err != nil {
		return fail(exitUsage, err)
	}
	ctx := context.Background()
	info, err := prov.Info(ctx)
	if err != nil {
		return fail(exitError, err)
	}
	fmt.Fprintf(stdout, "model: %s via %s (digest %s)\n", info.Model, info.Provider, cmp.Or(info.Digest, "unknown"))

	text := sampleText
	if *file != "" {
		b, err := os.ReadFile(*file)
		if err != nil {
			return fail(exitError, err)
		}
		text = string(b)
	}
	today := time.Now().In(p.Location).Format("2006-01-02") // ui.timezone (§7.1)
	c := &llm.Classifier{Provider: prov, Model: info, Seed: l.Seed, NumCtx: l.NumCtx, MaxTokens: l.MaxTokens, MaxInputChars: l.MaxInputChars}
	res, err := c.Propose(ctx, llm.Input{Categories: pipeline.LLMCategories(p), Today: today, Text: text})
	if err != nil {
		return fail(exitError, fmt.Errorf("%w (attempts %d)", err, res.Attempts))
	}
	o := res.Output
	amount := "null"
	if o.Amount != nil {
		amount = o.Amount.Value + " " + o.Amount.Currency
	}
	fmt.Fprintf(stdout, "category: %s\nissuer: %s\ndate: %s\ndoc_type: %s\namount: %s\nconfidence: %.3f\nprompt tokens: %d, attempts: %d, duration: %s\n",
		o.Category, o.Issuer, o.DocumentDate, o.DocType, amount, float64(o.ConfidencePM)/1000,
		res.PromptTokens, res.Attempts, res.Duration.Round(time.Millisecond))
	return exitOK
}

// checkPolicy is the policy at path, or the example policy.
func checkPolicy(path string) (*config.Policy, error) {
	var loaded *config.Loaded
	var err error
	if path != "" {
		loaded, err = config.Load(path)
	} else {
		loaded, err = config.Parse(configs.PolicyExample)
	}
	if err != nil {
		return nil, err
	}
	return loaded.Policy, nil
}

const sampleText = `Musterwerk Energie AG
Industriestrasse 1, 9490 Musterdorf
Rechnung Nr. 2026-11-4711
Rechnungsdatum: 03.11.2026
Stromlieferung Oktober 2026
Total zu bezahlen CHF 123.45
Zahlbar bis 03.12.2026`
