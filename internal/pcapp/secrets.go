package pcapp

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Protector encrypts data for the current Windows user (DPAPI, §20.6); tests use a fake.
type Protector interface {
	Protect(plain []byte) ([]byte, error)
	Unprotect(blob []byte) ([]byte, error)
}

// ErrUnreadable: key.dpapi or token.dpapi cannot be decrypted (Windows password reset, copied
// profile, another account): state *Error: run setup again* (§20.4.2).
var ErrUnreadable = errors.New("cannot be decrypted for this Windows account; run setup again")

var tokenRe = regexp.MustCompile(`^ts_[A-Za-z0-9_-]{20,}$`)

// ValidToken checks the form of the API token (§20.3 step 7).
func ValidToken(t string) bool { return tokenRe.MatchString(t) }

// NewKey generates the tunnel key pair (§20.3 step 4).
func NewKey() (ed25519.PrivateKey, error) {
	_, k, err := ed25519.GenerateKey(rand.Reader)
	return k, err
}

// PublicLine is the public key in authorized_keys format with a comment (pc-tunnel.pub).
func PublicLine(k ed25519.PrivateKey, comment string) (string, error) {
	pub, err := ssh.NewPublicKey(k.Public())
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
	if comment != "" {
		line += " " + comment
	}
	return line, nil
}

// SaveKey stores the private key with DPAPI only; it is never written in clear text (D30).
func SaveKey(p Protector, path string, k ed25519.PrivateKey) error {
	block, err := ssh.MarshalPrivateKey(k, "")
	if err != nil {
		return err
	}
	plain := pem.EncodeToMemory(block)
	defer clear(plain)
	blob, err := p.Protect(plain)
	if err != nil {
		return fmt.Errorf("DPAPI: %w", err)
	}
	return WriteFileAtomic(path, blob)
}

// LoadKey decrypts key.dpapi.
func LoadKey(p Protector, path string) (ed25519.PrivateKey, error) {
	blob, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	plain, err := p.Unprotect(blob)
	if err != nil {
		return nil, fmt.Errorf("key.dpapi %w", ErrUnreadable)
	}
	defer clear(plain)
	raw, err := ssh.ParseRawPrivateKey(plain)
	if err != nil {
		return nil, fmt.Errorf("key.dpapi: %w", err)
	}
	return asEd25519(raw)
}

func asEd25519(raw any) (ed25519.PrivateKey, error) {
	switch k := raw.(type) {
	case ed25519.PrivateKey:
		return k, nil
	case *ed25519.PrivateKey:
		return *k, nil
	}
	return nil, fmt.Errorf("the key is %T, want ed25519", raw)
}

// ParseOldKey reads the C59 key file ~/.ssh/tidysafe_tunnel with its passphrase (§20.3 step 4).
func ParseOldKey(pemBytes, passphrase []byte) (ed25519.PrivateKey, error) {
	raw, err := ssh.ParseRawPrivateKeyWithPassphrase(pemBytes, passphrase)
	if err != nil {
		return nil, err
	}
	return asEd25519(raw)
}

// SaveToken stores the API token with DPAPI.
func SaveToken(p Protector, path, token string) error {
	if !ValidToken(token) {
		return errors.New("the API token has an unexpected form")
	}
	blob, err := p.Protect([]byte(token))
	if err != nil {
		return fmt.Errorf("DPAPI: %w", err)
	}
	return WriteFileAtomic(path, blob)
}

// LoadToken decrypts token.dpapi.
func LoadToken(p Protector, path string) (string, error) {
	blob, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	plain, err := p.Unprotect(blob)
	if err != nil {
		return "", fmt.Errorf("token.dpapi %w", ErrUnreadable)
	}
	t := string(plain)
	clear(plain)
	if !ValidToken(t) {
		return "", errors.New("token.dpapi holds no valid token; run setup --new-token")
	}
	return t, nil
}
