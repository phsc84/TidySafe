package pcapp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// DataEnv overrides the data folder, for tests only (App. I.1). The mutex, the Run entry and
// the protocol stay the same, so it is no way to run a second instance.
const DataEnv = "TIDYSAFE_PC_DATA"

// Files are the paths in the data folder (§20.3 "What is on the PC afterwards").
type Files struct{ Dir string }

// DataFiles returns the data folder %LOCALAPPDATA%\TidySafe (local, not roaming, §20.8).
func DataFiles() (Files, error) {
	if d := os.Getenv(DataEnv); d != "" {
		return Files{Dir: d}, nil
	}
	dir := os.Getenv("LOCALAPPDATA")
	if dir == "" {
		d, err := os.UserConfigDir()
		if err != nil {
			return Files{}, err
		}
		dir = d
	}
	return Files{Dir: filepath.Join(dir, "TidySafe")}, nil
}

func (f Files) Config() string  { return filepath.Join(f.Dir, "config.json") }
func (f Files) State() string   { return filepath.Join(f.Dir, "state.json") }
func (f Files) Key() string     { return filepath.Join(f.Dir, "key.dpapi") }
func (f Files) PubKey() string  { return filepath.Join(f.Dir, "pc-tunnel.pub") }
func (f Files) Token() string   { return filepath.Join(f.Dir, "token.dpapi") }
func (f Files) Anchors() string { return filepath.Join(f.Dir, "anchors.log") }
func (f Files) Log() string     { return filepath.Join(f.Dir, "app.log") }

// Profiles are the browser profiles from before C137, with the saved password of the web pages.
func (f Files) Profiles() []string {
	return []string{filepath.Join(f.Dir, "Chrome"), filepath.Join(f.Dir, "Edge")}
}

// DeleteProfiles deletes them. A browser window that is still open keeps files in use; then the next
// start tries again.
func (f Files) DeleteProfiles() error {
	var errs []error
	for _, p := range f.Profiles() {
		errs = append(errs, os.RemoveAll(p))
	}
	return errors.Join(errs...)
}

// OldProgramDir is %LOCALAPPDATA%\Programs\TidySafe, the install folder before C138; setup and uninstall
// clear it. "" if it is not known. It does not follow DataEnv.
func OldProgramDir() string {
	dir := os.Getenv("LOCALAPPDATA")
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "Programs", "TidySafe")
}

// ExeName is the program's file name.
const ExeName = "tidysafe-pc.exe"

// WriteFileAtomic writes a file through a temp file in the same folder and a rename (§20.8),
// creating the folder if needed. Adapted from DeskSafe's internal/fsutil.WriteAtomic.
func WriteFileAtomic(dst string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(dst), ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// State is state.json (App. I.2). It can be rebuilt: without it the next poll is a first run.
type State struct {
	LastSeq             int64                `json:"last_seq"`
	Attention           []string             `json:"attention"`
	LastSummaryBalloon  time.Time            `json:"last_summary_balloon,omitzero"`
	LastCriticalBalloon map[string]time.Time `json:"last_critical_balloon,omitempty"`
	AuthWarned          bool                 `json:"auth_warned"`
	// Window and Columns belong to the window (§18.4, §18.5): its place and the widths of the columns by
	// table, in pixels at 96 dpi.
	Window  *WindowPlace     `json:"window,omitempty"`
	Columns map[string][]int `json:"columns,omitempty"`
}

// WindowPlace is the normal place of the window on the screen, in pixels, and its scale.
type WindowPlace struct {
	X         int  `json:"x"`
	Y         int  `json:"y"`
	Width     int  `json:"width"`
	Height    int  `json:"height"`
	Maximized bool `json:"maximized"`
}

// LoadState reads state.json; ok is false when it is missing or unreadable.
func LoadState(path string) (s State, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &s) != nil || s.LastSeq < 0 {
		return State{}, false
	}
	return s, true
}

// SaveState writes state.json atomically.
func SaveState(path string, s State) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, append(b, '\n'))
}

// ProtocolOpen is the link Windows passes to the app when a notification is clicked (§20.3). It is
// registered without %1, so a page that opens it can bring up the window and pass nothing.
const ProtocolOpen = "tidysafe"

// OldProtocols started a maintenance run from the web pages (C132); setup removes them.
var OldProtocols = []string{"tidysafe-edit-rules", "tidysafe-edit-settings"}
