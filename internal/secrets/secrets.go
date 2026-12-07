// Package secrets is the file backend for the UI password and API token hashes (SPEC §6.5, D3)
// and for the HMAC key of the IBAN sender keys (state/sender.key, §10.8).
//
// secrets.yaml contains only bcrypt hashes. Both files must be regular files with mode 0600
// owned by the daemon user; anything else is refused (S9). Writes are atomic (temp file, fsync,
// rename, directory fsync). sender.key is created once and never replaced: replacing it would
// invalidate every learned IBAN sender key.
package secrets

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
	"golang.org/x/crypto/bcrypt"
)

const (
	// BcryptCost is the bcrypt cost for stored hashes (§6.5).
	BcryptCost = 12
	// FileMode is the required permission of secrets.yaml and sender.key.
	FileMode fs.FileMode = 0o600
	// MinPasswordChars and MaxPasswordBytes bound the UI password (§6.5; bcrypt reads 72 bytes).
	MinPasswordChars = 12
	MaxPasswordBytes = 72
	// TokenPrefix starts every API token; the token is 32 random bytes, base64url (§6.5).
	TokenPrefix = "ts_"
	tokenBytes  = 32
	// SenderKeyName is the file name of the HMAC key below state_dir; it has SenderKeyLen bytes.
	SenderKeyName = "sender.key"
	SenderKeyLen  = 32
)

var (
	// ErrInsecure: wrong file type, mode or owner. The daemon refuses to start (S9).
	ErrInsecure = errors.New("secrets: insecure file")
	// ErrMalformed: the content is not valid (unknown keys, bad hash, wrong key length).
	ErrMalformed = errors.New("secrets: malformed file")
	// ErrMissing: a required secret is not set (S9).
	ErrMissing = errors.New("secrets: secret not set")
	// ErrWeakPassword: the password does not meet MinPasswordChars or MaxPasswordBytes.
	ErrWeakPassword = errors.New("secrets: password does not meet the requirements")
)

// File is the content of secrets.yaml.
type File struct {
	UIPasswordBcrypt string `yaml:"ui_password_bcrypt,omitempty"`
	APITokenBcrypt   string `yaml:"api_token_bcrypt,omitempty"`
}

// Load reads secrets.yaml after checking that it is a regular file with mode 0600 owned by
// owner (the daemon's uid; ignored where uids do not exist). A missing file wraps fs.ErrNotExist.
func Load(path string, owner int) (*File, error) {
	data, err := readChecked(path, owner)
	if err != nil {
		return nil, err
	}
	var f File
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %s: %v", ErrMalformed, path, err)
	}
	for name, h := range map[string]string{"ui_password_bcrypt": f.UIPasswordBcrypt, "api_token_bcrypt": f.APITokenBcrypt} {
		if h == "" {
			continue
		}
		if cost, err := bcrypt.Cost([]byte(h)); err != nil || cost < BcryptCost {
			return nil, fmt.Errorf("%w: %s: %s is not a bcrypt hash with cost >= %d", ErrMalformed, path, name, BcryptCost)
		}
	}
	return &f, nil
}

// Check is startup check S9 for the content: the UI password is set, and the API token is set
// when the API is enabled (ui.api.enabled).
func (f *File) Check(apiEnabled bool) error {
	if f.UIPasswordBcrypt == "" {
		return fmt.Errorf("%w: ui-password (run: tidysafe secrets set ui-password)", ErrMissing)
	}
	if apiEnabled && f.APITokenBcrypt == "" {
		return fmt.Errorf("%w: api-token, required by ui.api.enabled (run: tidysafe secrets set api-token)", ErrMissing)
	}
	return nil
}

// PasswordOK reports whether pw matches the stored UI password.
func (f *File) PasswordOK(pw []byte) bool {
	return f.UIPasswordBcrypt != "" && bcrypt.CompareHashAndPassword([]byte(f.UIPasswordBcrypt), pw) == nil
}

// TokenOK reports whether token matches the stored API token.
func (f *File) TokenOK(token string) bool {
	return f.APITokenBcrypt != "" && strings.HasPrefix(token, TokenPrefix) &&
		bcrypt.CompareHashAndPassword([]byte(f.APITokenBcrypt), []byte(token)) == nil
}

// CheckPassword enforces the password requirements: at least MinPasswordChars characters,
// at most MaxPasswordBytes bytes, valid UTF-8, no control characters.
func CheckPassword(pw []byte) error {
	switch {
	case !utf8.Valid(pw):
		return fmt.Errorf("%w: not valid UTF-8", ErrWeakPassword)
	case utf8.RuneCount(pw) < MinPasswordChars:
		return fmt.Errorf("%w: at least %d characters", ErrWeakPassword, MinPasswordChars)
	case len(pw) > MaxPasswordBytes:
		return fmt.Errorf("%w: at most %d bytes", ErrWeakPassword, MaxPasswordBytes)
	case bytes.ContainsFunc(pw, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return fmt.Errorf("%w: no control characters", ErrWeakPassword)
	}
	return nil
}

// SetUIPassword stores the bcrypt hash of pw, keeping the API token (§6.5).
func SetUIPassword(path string, owner int, pw []byte) error {
	if err := CheckPassword(pw); err != nil {
		return err
	}
	h, err := bcrypt.GenerateFromPassword(pw, BcryptCost)
	if err != nil {
		return fmt.Errorf("secrets: %w", err)
	}
	return update(path, owner, func(f *File) { f.UIPasswordBcrypt = string(h) })
}

// NewAPIToken generates a token, stores its bcrypt hash (replacing the old one, which stops
// working at the next reload) and returns the token. It is shown once and never stored (§6.5).
func NewAPIToken(path string, owner int, rnd io.Reader) (string, error) {
	if rnd == nil {
		rnd = rand.Reader
	}
	raw := make([]byte, tokenBytes)
	if _, err := io.ReadFull(rnd, raw); err != nil {
		return "", fmt.Errorf("secrets: random: %w", err)
	}
	token := TokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	h, err := bcrypt.GenerateFromPassword([]byte(token), BcryptCost)
	if err != nil {
		return "", fmt.Errorf("secrets: %w", err)
	}
	if err := update(path, owner, func(f *File) { f.APITokenBcrypt = string(h) }); err != nil {
		return "", err
	}
	return token, nil
}

// update loads the file (or starts empty if it does not exist), applies fn and writes atomically.
func update(path string, owner int, fn func(*File)) error {
	f, err := Load(path, owner)
	if errors.Is(err, fs.ErrNotExist) {
		f, err = &File{}, nil
	}
	if err != nil {
		return err
	}
	fn(f)
	data, err := yaml.Marshal(f)
	if err != nil {
		return fmt.Errorf("secrets: %w", err)
	}
	return writeAtomic(path, data)
}

// EnsureSenderKey returns state_dir/sender.key, creating it with 32 random bytes on first use
// (§10.8). An existing key is checked (type, mode, owner, length) and never replaced.
func EnsureSenderKey(stateDir string, owner int, rnd io.Reader) (key []byte, created bool, err error) {
	path := filepath.Join(stateDir, SenderKeyName)
	key, err = readChecked(path, owner)
	if err == nil {
		if len(key) != SenderKeyLen {
			return nil, false, fmt.Errorf("%w: %s has %d bytes, want %d", ErrMalformed, path, len(key), SenderKeyLen)
		}
		return key, false, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, false, err
	}
	if rnd == nil {
		rnd = rand.Reader
	}
	key = make([]byte, SenderKeyLen)
	if _, err := io.ReadFull(rnd, key); err != nil {
		return nil, false, fmt.Errorf("secrets: random: %w", err)
	}
	tmp, err := writeTemp(stateDir, ".sender-key-*.tmp", key)
	if err != nil {
		return nil, false, err
	}
	defer os.Remove(tmp)
	// Link, not rename: it fails if the key appeared meanwhile, so a key is never replaced.
	if err := os.Link(tmp, path); err != nil {
		return nil, false, fmt.Errorf("secrets: %w", err)
	}
	if err := syncDir(stateDir); err != nil {
		return nil, false, err
	}
	return key, true, nil
}

// readChecked reads a secret file after verifying type, mode and owner on the opened file.
func readChecked(path string, owner int) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("secrets: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", ErrInsecure, path)
	}
	fh, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("secrets: %w", err)
	}
	defer fh.Close()
	opened, err := fh.Stat()
	if err != nil {
		return nil, fmt.Errorf("secrets: %w", err)
	}
	if !os.SameFile(fi, opened) {
		return nil, fmt.Errorf("%w: %s changed while opening", ErrInsecure, path)
	}
	if err := checkModeOwner(path, opened, owner); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(fh, 64<<10))
	if err != nil {
		return nil, fmt.Errorf("secrets: %w", err)
	}
	return data, nil
}

// writeAtomic replaces path with data: temp file (0600) in the same directory, fsync, rename,
// directory fsync.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := writeTemp(dir, ".secrets-*.tmp", data)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return fmt.Errorf("secrets: %w", err)
	}
	return syncDir(dir)
}

func writeTemp(dir, pattern string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, pattern) // created with mode 0600
	if err != nil {
		return "", fmt.Errorf("secrets: %w", err)
	}
	name := f.Name()
	fail := func(err error) (string, error) {
		f.Close()
		os.Remove(name)
		return "", fmt.Errorf("secrets: %w", err)
	}
	if err := f.Chmod(FileMode); err != nil {
		return fail(err)
	}
	if _, err := f.Write(data); err != nil {
		return fail(err)
	}
	if err := f.Sync(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		os.Remove(name)
		return "", fmt.Errorf("secrets: %w", err)
	}
	return name, nil
}
