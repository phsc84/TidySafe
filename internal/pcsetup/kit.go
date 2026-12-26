package pcsetup

import (
	"embed"
	"errors"
	"io/fs"
)

// The Mac kit (§20.3.1, C111): what scripts\build-app.ps1 puts into kit/ before it builds the PC app.
// It is data for the Mac and never runs on the PC.

//go:embed kit
var kitFS embed.FS

// kitFile is one file of ~/tidysafe-install on the Mac.
type kitFile struct {
	name    string // below ~/tidysafe-install
	src     string // in kit/
	exec    bool
	missing bool // written only if the Mac has none: the user's own settings live there
}

var kitFiles = []kitFile{
	{name: "bin/tidysafe", src: "bin/tidysafe", exec: true},
	{name: "install.sh", src: "install.sh", exec: true},
	{name: "uninstall.sh", src: "uninstall.sh", exec: true},
	{name: "golive-check.sh", src: "golive-check.sh", exec: true},
	{name: "tidysafe.plist", src: "tidysafe.plist"},
	{name: "tidysafe-ingest.plist", src: "tidysafe-ingest.plist"},
	{name: "tidysafe-pf.plist", src: "tidysafe-pf.plist"},
	{name: "tidysafe-llm.plist", src: "tidysafe-llm.plist"},
	{name: "tidysafe.anchor", src: "tidysafe.anchor"},
	{name: "tidysafe-sshd.conf", src: "tidysafe-sshd.conf"},
	{name: "policy.yaml", src: "policy.example.yaml", missing: true},
	{name: "rules.yaml", src: "rules.example.yaml", missing: true},
}

// ErrNoKit says that this build carries no Mac kit (a development build without scripts\build-dev.ps1).
var ErrNoKit = errors.New("this tidysafe-pc.exe carries no Mac program; build it with scripts\\build-dev.ps1")

// Kit is the Mac kit; tests replace it.
type Kit interface {
	Read(src string) ([]byte, error)
}

type embeddedKit struct{}

func (embeddedKit) Read(src string) ([]byte, error) {
	b, err := kitFS.ReadFile("kit/" + src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoKit
	}
	return b, err
}

// EmbeddedKit is the kit built into this program.
var EmbeddedKit Kit = embeddedKit{}
