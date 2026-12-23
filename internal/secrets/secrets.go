// Package secrets is the file backend for the tokens of the paired PCs (SPEC §6.5, D3) and for the
// HMAC key of the IBAN sender keys (state/sender.key, §10.8).
//
// secrets.yaml contains only hashes. Both files must be regular files with mode 0600 owned by the
// daemon user; anything else is refused (S9). Writes are atomic (temp file, fsync, rename,
// directory fsync). sender.key is created once and never replaced: replacing it would invalidate
// every learned IBAN sender key.
package secrets

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

const (
	// FileMode is the required permission of secrets.yaml and sender.key.
	FileMode fs.FileMode = 0o600
	// TokenPrefix starts every token; the token is 32 random bytes, base64url (§6.5).
	TokenPrefix = "ts_"
	tokenBytes  = 32
	// SenderKeyName is the file name of the HMAC key below state_dir; it has SenderKeyLen bytes.
	SenderKeyName = "sender.key"
	SenderKeyLen  = 32
)

var (
	// ErrInsecure: wrong file type, mode or owner. The daemon refuses to start (S9).
	ErrInsecure = errors.New("secrets: insecure file")
	// ErrMalformed: the content is not valid (unknown keys, bad entry, wrong key length).
	ErrMalformed = errors.New("secrets: malformed file")
	// ErrName: the name of a PC has another form.
	ErrName = errors.New("secrets: the name of a PC has 1 to 32 characters: letters, digits, _ and -")
	// ErrUnknown: no token has this name.
	ErrUnknown = errors.New("secrets: no PC has this name")
)

// File is the content of secrets.yaml.
type File struct {
	PCTokens []PCToken `yaml:"pc_tokens,omitempty"`

	// The password of the web pages and their only token, from before C137. They open nothing any
	// more; the first token of a PC removes them.
	OldPassword string `yaml:"ui_password_bcrypt,omitempty"`
	OldToken    string `yaml:"api_token_bcrypt,omitempty"`
}

// PCToken is the token of one paired PC. SHA-256 is enough for 256 random bits.
type PCToken struct {
	Name    string `yaml:"name"`
	SHA256  string `yaml:"sha256"`
	Created string `yaml:"created"`
}

var (
	nameRE = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)
	hashRE = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Load reads secrets.yaml after checking that it is a regular file with mode 0600 owned by
// owner (the daemon's uid; ignored where uids do not exist) and that every entry is well-formed (S9).
// Without the file there is no token, and nobody can use the interface.
func Load(path string, owner int) (*File, error) {
	data, err := readChecked(path, owner)
	if errors.Is(err, fs.ErrNotExist) {
		return &File{}, nil
	}
	if err != nil {
		return nil, err
	}
	var f File
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: %s: %v", ErrMalformed, path, err)
	}
	seen := map[string]bool{}
	for i, t := range f.PCTokens {
		_, terr := time.Parse(time.RFC3339, t.Created)
		if !nameRE.MatchString(t.Name) || !hashRE.MatchString(t.SHA256) || terr != nil || seen[t.Name] {
			return nil, fmt.Errorf("%w: %s: entry %d of pc_tokens is not valid", ErrMalformed, path, i+1)
		}
		seen[t.Name] = true
	}
	return &f, nil
}

// PC returns the name of the PC the token belongs to. The comparison takes the same time for
// every token.
func (f *File) PC(token string) (name string, ok bool) {
	sum := sha256.Sum256([]byte(token))
	got := []byte(hex.EncodeToString(sum[:]))
	for _, t := range f.PCTokens {
		if subtle.ConstantTimeCompare(got, []byte(t.SHA256)) == 1 {
			name, ok = t.Name, true
		}
	}
	return name, ok && strings.HasPrefix(token, TokenPrefix)
}

// NewPCToken generates a token for a PC, stores its hash (replacing the one with this name, which
// stops working at once) and returns the token. It is shown once and never stored (§6.5).
func NewPCToken(path string, owner int, name string, now time.Time, rnd io.Reader) (string, error) {
	if !nameRE.MatchString(name) {
		return "", ErrName
	}
	if rnd == nil {
		rnd = rand.Reader
	}
	raw := make([]byte, tokenBytes)
	if _, err := io.ReadFull(rnd, raw); err != nil {
		return "", fmt.Errorf("secrets: random: %w", err)
	}
	token := TokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	sum := sha256.Sum256([]byte(token))
	entry := PCToken{Name: name, SHA256: hex.EncodeToString(sum[:]), Created: now.UTC().Format(time.RFC3339)}
	if err := update(path, owner, func(f *File) error {
		f.OldPassword, f.OldToken = "", ""
		if i := f.index(name); i >= 0 {
			f.PCTokens[i] = entry
		} else {
			f.PCTokens = append(f.PCTokens, entry)
		}
		return nil
	}); err != nil {
		return "", err
	}
	return token, nil
}

// RemovePCToken shuts one PC out.
func RemovePCToken(path string, owner int, name string) error {
	return update(path, owner, func(f *File) error {
		i := f.index(name)
		if i < 0 {
			return ErrUnknown
		}
		f.PCTokens = slices.Delete(f.PCTokens, i, i+1)
		return nil
	})
}

func (f *File) index(name string) int {
	return slices.IndexFunc(f.PCTokens, func(t PCToken) bool { return t.Name == name })
}

// update loads the file, applies fn and writes atomically.
func update(path string, owner int, fn func(*File) error) error {
	f, err := Load(path, owner)
	if err == nil {
		err = fn(f)
	}
	if err != nil {
		return err
	}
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
