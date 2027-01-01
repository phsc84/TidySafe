package pcgui

import (
	"errors"
	"strconv"
	"strings"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

// pcPage shows and changes the settings of this PC (C232). It needs nothing from the Mac, so it is
// there without a connection too.
type pcPage struct{}

// load asks the Mac only if the window has opened on this page (C241): the sidebar shows what comes with every answer.
func (pcPage) load(s *session) {
	if !s.known {
		fetch(s, "/v1/settings", func(wire.Settings) {})
	}
}
func (pcPage) loaded() bool { return true }

func (pcPage) view(s *session) view.Page {
	c := s.opt.App.Settings()
	d := view.PCSettings{Chosen: c.MoveBackFolder != "", Notifications: c.ShowNotifications, AtLogon: c.OpenAtLogon,
		Poll: c.PollIntervalSeconds, Summary: c.NotifyMinIntervalSeconds, Offline: c.OfflineNotifyAfterSeconds,
		Address: c.SSHAddr(), User: c.AdminUser, HostKey: c.HostFingerprint(), UIPort: c.UIPort, Path: s.opt.ConfigPath}
	var err error
	if d.MoveBack, err = s.moveBackTo(); err != nil {
		d.MoveBack = "The Downloads folder of this PC was not found."
	}
	if strings.HasPrefix(c.ArchiveFolder, `\\`) { // one with a drive letter, from before C207, changes nothing
		d.Archive = c.ArchiveFolder
	}
	return view.PC(d)
}

func (pcPage) act(s *session, a view.Act) {
	switch a.Name {
	case view.ActMoveBackTo:
		start, _ := s.moveBackTo() // without one the picker begins where it likes
		if dir, ok := s.f.pickFolder("Folder for documents you move back", start); ok {
			s.kept(s.opt.App.SetMoveBackFolder(dir))
		}
	case view.ActMoveBackDefault:
		s.kept(s.opt.App.SetMoveBackFolder(""))
	case view.ActForgetArchive:
		s.kept(s.opt.App.SetArchiveFolder(""))
	}
}

func (pcPage) input(s *session, field, value string, _ bool) {
	c := s.opt.App.Settings()
	flag := func(old bool, set func(bool) error) {
		if on := value != ""; on != old {
			s.kept(set(on))
		}
	}
	interval := func(old int, i pcapp.Interval) {
		if n, err := strconv.Atoi(value); err == nil && n != old {
			s.kept(s.opt.App.SetInterval(i, n))
		}
	}
	switch field {
	case view.InputNotifications:
		flag(c.ShowNotifications, s.opt.App.SetShowNotifications)
	case view.InputAtLogon:
		flag(c.OpenAtLogon, s.opt.App.SetOpenAtLogon)
	case view.InputPoll:
		interval(c.PollIntervalSeconds, pcapp.PollEvery)
	case view.InputSummary:
		interval(c.NotifyMinIntervalSeconds, pcapp.SummaryEvery)
	case view.InputOffline:
		interval(c.OfflineNotifyAfterSeconds, pcapp.OfflineAfter)
	}
}

// moveBackTo is the folder for documents moved back: the chosen one, or Downloads.
func (s *session) moveBackTo() (string, error) {
	if dir := s.opt.App.Settings().MoveBackFolder; dir != "" {
		return dir, nil
	}
	return s.f.downloads()
}

// kept says what became of a change to the settings of this PC; the page shows the value.
func (s *session) kept(err error) {
	var bad *pcapp.ConfigError
	switch {
	case err == nil:
		s.message = nil
	case errors.Is(err, pcapp.ErrPath):
		s.message = &view.Message{Tone: wire.ToneWarning, Text: "Nothing was changed. This folder cannot be used."}
	case errors.Is(err, pcapp.ErrNotRead):
		s.message = &view.Message{Tone: wire.ToneWarning, Text: "Nothing was changed. The settings of this PC could not be read. Run setup first."}
	case errors.As(err, &bad):
		s.message = &view.Message{Tone: wire.ToneWarning, Text: "Nothing was changed. This value cannot be used.", Details: err.Error()}
	default:
		s.opt.Log.Error("window: settings of this PC", "error", err.Error())
		s.message = &view.Message{Tone: wire.ToneWarning, Text: "The change counts only until TidySafe is closed. It could not be saved.", Details: err.Error()}
	}
	s.f.render()
}
