// Package pcapp is the platform-neutral core of the PC app tidysafe-pc (SPEC §20, D29–D32):
// configuration and state, the tunnel supervisor on an embedded SSH client, the client of the API,
// the poller, the anchor check and the state machine behind the tray icon. It opens no port (I17).
// Everything Windows-specific is behind interfaces and lives in pcapp/win (§5.1).
package pcapp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Defaults of App. I.1.
const (
	ConfigVersion    = 1
	defaultPoll      = 10  // seconds
	defaultPollOld   = 120 // until C227; setup wrote it into every config.json
	DefaultUIPort    = 8484
	DefaultAdminHost = "tidysafe-admin"
	// TunnelUser is the forward-only account on the Mac (§20.2, I15).
	TunnelUser = "tidysafe-tunnel"
)

// Config is config.json (App. I.1). It holds no secrets.
type Config struct {
	V                         int    `json:"v"`
	Host                      string `json:"host"`
	SSHPort                   int    `json:"ssh_port"`
	UIPort                    int    `json:"ui_port"`
	HostKey                   string `json:"host_key"`
	AdminHost                 string `json:"admin_host"`
	AdminUser                 string `json:"admin_user"` // the admin's short name for maintenance runs (C111, C112)
	PollIntervalSeconds       int    `json:"poll_interval_seconds"`
	NotifyMinIntervalSeconds  int    `json:"notify_min_interval_seconds"`
	OfflineNotifyAfterSeconds int    `json:"offline_notify_after_seconds"`
	ShowNotifications         bool   `json:"show_notifications"`
	OpenAtLogon               bool   `json:"open_at_logon"`
	// ArchiveFolder is ui.archive_shown_as of the Mac, once the user has agreed to open folders below it.
	ArchiveFolder string `json:"archive_folder,omitempty"`
	// MoveBackFolder is where documents moved back are saved; "" is the Downloads folder of Windows (C231).
	MoveBackFolder string `json:"move_back_folder,omitempty"`
}

// DefaultConfig returns the defaults of App. I.1; host and host_key come from setup.
func DefaultConfig() Config {
	return Config{V: ConfigVersion, SSHPort: 22, UIPort: DefaultUIPort, AdminHost: DefaultAdminHost,
		PollIntervalSeconds: defaultPoll, NotifyMinIntervalSeconds: 600, OfflineNotifyAfterSeconds: 600,
		ShowNotifications: true, OpenAtLogon: true}
}

// ConfigError names the key of config.json that is wrong (App. I.1: unknown keys or values out of
// range are an error, never a silent default, §20.8).
type ConfigError struct{ Key, Problem string }

func (e *ConfigError) Error() string { return "config.json: " + e.Key + ": " + e.Problem }

var (
	hostRe      = regexp.MustCompile(`^[A-Za-z0-9.:-]+$`)
	adminHostRe = regexp.MustCompile(`^[A-Za-z0-9._@][A-Za-z0-9._@-]*$`)
	// AdminUserRe is a macOS short name.
	AdminUserRe = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)
)

// ParseConfig decodes config.json strictly onto the defaults and validates it.
func ParseConfig(b []byte) (Config, error) {
	c := DefaultConfig()
	dec := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(b, []byte("\ufeff"))))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		var te *json.UnmarshalTypeError
		switch {
		case strings.HasPrefix(err.Error(), "json: unknown field "):
			key := strings.Trim(strings.TrimPrefix(err.Error(), "json: unknown field "), `"`)
			return c, &ConfigError{Key: key, Problem: "unknown key"}
		case errors.As(err, &te):
			return c, &ConfigError{Key: te.Field, Problem: "wrong type, want " + te.Type.String()}
		}
		return c, &ConfigError{Key: "(file)", Problem: err.Error()}
	}
	if dec.More() {
		return c, &ConfigError{Key: "(file)", Problem: "more than one JSON object"}
	}
	if c.PollIntervalSeconds == defaultPollOld {
		c.PollIntervalSeconds = defaultPoll
	}
	return c, c.Validate()
}

// Validate checks the ranges of App. I.1.
func (c Config) Validate() error {
	bad := func(key, problem string) error { return &ConfigError{Key: key, Problem: problem} }
	in := func(v, lo, hi int) bool { return v >= lo && v <= hi }
	switch {
	case c.V != ConfigVersion:
		return bad("v", "must be 1")
	case c.Host == "" || !hostRe.MatchString(c.Host):
		return bad("host", "missing or not a host name or address")
	case !in(c.SSHPort, 1, 65535):
		return bad("ssh_port", "must be 1-65535")
	case !in(c.UIPort, 1024, 49151):
		return bad("ui_port", "must be 1024-49151 and equal the port of ui.bind on the Mac")
	case c.AdminHost == "" || !adminHostRe.MatchString(c.AdminHost):
		return bad("admin_host", "not a host name of ~/.ssh/config")
	case c.AdminUser != "" && !AdminUserRe.MatchString(c.AdminUser):
		return bad("admin_user", "not a short name of a Mac user")
	case c.ArchiveFolder != "" && !ArchiveRootOK(c.ArchiveFolder):
		return bad("archive_folder", "not a folder of this PC")
	case c.MoveBackFolder != "" && !moveBackOK(c.MoveBackFolder):
		return bad("move_back_folder", "not the full path of a folder")
	}
	for i := range intervalRanges {
		if err := Interval(i).check(*Interval(i).of(&c)); err != nil {
			return err
		}
	}
	if _, err := c.HostPublicKey(); err != nil {
		return bad("host_key", err.Error())
	}
	return nil
}

// Interval is one of the times of the settings.
type Interval int

// Intervals: how often the Mac is asked, how often a notification sums up, and how long the Mac may be
// out of reach before a notification says so.
const (
	PollEvery Interval = iota
	SummaryEvery
	OfflineAfter
)

var intervalRanges = [...]struct {
	key    string
	lo, hi int // seconds
}{PollEvery: {"poll_interval_seconds", 5, 3600}, SummaryEvery: {"notify_min_interval_seconds", 0, 86400}, OfflineAfter: {"offline_notify_after_seconds", 60, 86400}}

func (i Interval) of(c *Config) *int {
	return [...]*int{&c.PollIntervalSeconds, &c.NotifyMinIntervalSeconds, &c.OfflineNotifyAfterSeconds}[i]
}

func (i Interval) check(seconds int) error {
	if r := intervalRanges[i]; seconds < r.lo || seconds > r.hi {
		return &ConfigError{Key: r.key, Problem: fmt.Sprintf("must be %d-%d", r.lo, r.hi)}
	}
	return nil
}

// HostPublicKey parses host_key, an ssh-ed25519 key in authorized_keys format (§20.3 step 3).
func (c Config) HostPublicKey() (ssh.PublicKey, error) {
	if c.HostKey == "" {
		return nil, errors.New("missing; run setup")
	}
	k, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(c.HostKey))
	if err != nil || len(bytes.TrimSpace(rest)) > 0 {
		return nil, errors.New("not a public key in authorized_keys format")
	}
	if k.Type() != ssh.KeyAlgoED25519 {
		return nil, fmt.Errorf("is %s, want ssh-ed25519", k.Type())
	}
	return k, nil
}

// HostFingerprint is the fingerprint of host_key, as the Mac shows it, "" for none.
func (c Config) HostFingerprint() string {
	k, err := c.HostPublicKey()
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(k)
}

// SSHAddr is the Mac's SSH address.
func (c Config) SSHAddr() string { return net.JoinHostPort(c.Host, strconv.Itoa(c.SSHPort)) }

// UIAddr is the address of the API on the Mac: never localhost (D2, §18.3). Nothing listens on the PC.
func (c Config) UIAddr() string { return "127.0.0.1:" + strconv.Itoa(c.UIPort) }

// LoadConfig reads and validates config.json.
func LoadConfig(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return DefaultConfig(), err
	}
	return ParseConfig(b)
}

// SaveConfig writes config.json atomically (§20.8).
func SaveConfig(path string, c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, append(b, '\n'))
}
