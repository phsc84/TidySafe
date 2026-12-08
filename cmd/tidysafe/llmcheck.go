package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/phsc84/tidysafe/configs"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/llm"
)

// / cmdLLMCheck tests a model server before the pipeline uses it (development helper, §17.2): it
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
	var loaded *config.Loaded
	var err error
	if *policyPath != "" {
		loaded, err = config.Load(*policyPath)
	} else {
		loaded, err = config.Parse(configs.PolicyExample)
	}
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe llm-check: %v\n", err)
		return exitError
	}
	p := loaded.Policy
	l := p.Classification.LLM
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["provider"] {
		l.Provider = *provider
	}
	if set["endpoint"] {
		l.Endpoint = *endpoint
	}
	if set["model"] {
		l.Model = *model
	}
	if set["disable-thinking"] {
		l.DisableThinking = *think
	}
	if set["num-ctx"] {
		l.NumCtx = *numCtx
	}
	if set["timeout"] {
		l.Timeout = config.Duration(*timeout)
	}
	if *policyPath == "" && !set["model"] {
		fmt.Fprintln(stderr, "tidysafe llm-check: --model is required without --policy (the example policy names no real model)")
		return exitUsage
	}

	prov, err := llm.New(llm.Config{Provider: l.Provider, Endpoint: l.Endpoint, Model: l.Model,
		ModelDigest: l.ModelDigest, DisableThinking: l.DisableThinking, Timeout: l.Timeout.D()})
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe llm-check: %v\n", err)
		return exitUsage
	}
	ctx := context.Background()
	info, err := prov.Info(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe llm-check: %v\n", err)
		return exitError
	}
	digest := info.Digest
	if digest == "" {
		digest = "unknown"
	}
	fmt.Fprintf(stdout, "model: %s via %s (digest %s)\n", info.Model, info.Provider, digest)

	text := sampleText
	if *file != "" {
		b, err := os.ReadFile(*file)
		if err != nil {
			fmt.Fprintf(stderr, "tidysafe llm-check: %v\n", err)
			return exitError
		}
		text = string(b)
	}
	var cats []llm.Category
	for _, id := range p.CategoriesByPrecedence() { // §7.5: sorted by precedence
		c := p.Categories[id]
		cats = append(cats, llm.Category{ID: id, Label: c.Label, Precedence: c.Precedence, Description: c.Description})
	}
	today := time.Now().In(p.Location).Format("2006-01-02") // ui.timezone (§7.1)
	c := &llm.Classifier{Provider: prov, Model: info, Seed: l.Seed, NumCtx: l.NumCtx, MaxTokens: l.MaxTokens, MaxInputChars: l.MaxInputChars}
	res, err := c.Propose(ctx, llm.Input{Categories: cats, Today: today, Text: text})
	if err != nil {
		fmt.Fprintf(stderr, "tidysafe llm-check: %v (attempts %d)\n", err, res.Attempts)
		return exitError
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

const sampleText = `Musterwerk Energie AG
Industriestrasse 1, 9490 Musterdorf
Rechnung Nr. 2026-11-4711
Rechnungsdatum: 03.11.2026
Stromlieferung Oktober 2026
Total zu bezahlen CHF 123.45
Zahlbar bis 03.12.2026`
