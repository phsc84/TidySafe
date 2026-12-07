package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/phsc84/tidysafe/internal/journal"
)

// FingerprintInput holds the values of §8.5. The SHA-256 values are lowercase hex.
type FingerprintInput struct {
	PolicySHA256    string `json:"policy_sha256"`
	RulesSHA256     string `json:"rules_sha256"`
	Provider        string `json:"provider"`
	Model           string `json:"model"`
	ModelDigest     string `json:"model_digest"`
	PromptSHA256    string `json:"prompt_sha256"`
	TidysafeVersion string `json:"tidysafe_version"`
}

// Fingerprint returns hex(SHA-256(JCS(input))) (§8.5). It identifies the policy, rules, model,
// prompt and binary that produced a decision (G2) and keys the dry-run memo (§8.3).
func Fingerprint(in FingerprintInput) (string, error) {
	b, err := journal.Canonicalize(in)
	if err != nil {
		return "", fmt.Errorf("config: fingerprint: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
