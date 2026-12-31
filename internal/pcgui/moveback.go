package pcgui

import (
	"errors"
	"io"
	"io/fs"

	"github.com/phsc84/tidysafe/internal/pcapp"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

// Moving a document back to this PC (C143), and the folder for it (C231).

// toDownloads saves the document in Downloads or the folder chosen instead (C231), checks it, and only
// then lets the Mac give up its copy (C143). If the Mac refuses, the document is in both places, and the message says so.
func (p *waitingPage) toDownloads(s *session) {
	if s.running != "" || !s.online() || !wire.FileID(p.w.FileID) {
		return
	}
	failed := func(text string, err error) {
		s.running = ""
		s.message = &view.Message{Tone: wire.ToneWarning, Text: "Nothing was changed. " + text, Details: err.Error()}
		s.f.render()
	}
	dir, err := s.moveBackTo()
	if err != nil {
		failed("The Downloads folder of this PC was not found.", err)
		return
	}
	id, version, path, probe := p.w.FileID, p.w.Version, p.path(""), p.became(s, "The document was moved back.")
	s.running = view.ActReturn
	s.message = &view.Message{Tone: wire.ToneInfo, Text: "Saving in " + dir + "…"}
	s.f.render()
	go func() {
		var w wire.Waiting
		var dst string
		_, err := s.opt.Mac.Get(s.ctx, path+"?reveal=1", &w) // the file gets its own name back, not the masked one
		if err == nil {
			dst, err = pcapp.SaveNew(dir, pcapp.FileName(w.Name), id, func(f io.Writer) error {
				return s.opt.Mac.Download(s.ctx, "/v1/documents/"+id+"/original", f)
			})
		}
		s.f.post(func() {
			if s.ctx.Err() != nil {
				return
			}
			if err != nil {
				s.opt.Log.Warn("window: move back to Downloads", "error", err.Error())
				var no *pcapp.Refused
				if errors.As(err, &no) {
					failed(no.Message, err)
				} else if errors.Is(err, fs.ErrNotExist) {
					failed("The folder "+dir+" was not found. You can choose another one in Settings.", err)
				} else {
					failed("The Mac did not send the whole document, or it could not be saved in "+dir+".", err)
				}
				return
			}
			s.running = "" // run sets it again
			if !s.online() {
				s.message = &view.Message{Tone: wire.ToneWarning, Text: "The Mac could not be reached. The document still waits there." + copyKept(dst)}
				s.f.render()
				return
			}
			s.run(action{name: view.ActReturn, path: path + "/return", body: wire.VersionRequest{Version: version}, kept: copyKept(dst),
				probe: probe,
				done: func(d wire.Done) {
					p.ended(s, d)
					s.message = &view.Message{Tone: wire.ToneOK, Text: "Moved back: " + dst}
				}})
		})
	}()
}

func copyKept(dst string) string { return " A copy is on this PC: " + dst }

// settingsPage shows the settings of the Mac and the one of this PC that is changed here (C231).
type settingsPage struct{ plainPage[wire.Settings] }

func (p *settingsPage) view(s *session) view.Page {
	p.show = func(d wire.Settings, _ view.ListState) view.Page {
		dir, err := s.moveBackTo()
		if err != nil {
			dir = "The Downloads folder of this PC was not found."
		}
		return view.Settings(d, dir, s.opt.App.MoveBackFolder() != "")
	}
	return p.plainPage.view(s)
}

func (p *settingsPage) act(s *session, a view.Act) {
	switch a.Name {
	case view.ActMoveBackTo:
		start, _ := s.moveBackTo() // without one the picker begins where it likes
		if dir, ok := s.f.pickFolder("Folder for documents you move back", start); ok {
			s.setMoveBack(dir)
		}
	case view.ActMoveBackDefault:
		s.setMoveBack("")
	default:
		p.plainPage.act(s, a)
	}
}

// moveBackTo is the folder for documents moved back: the chosen one, or Downloads.
func (s *session) moveBackTo() (string, error) {
	if dir := s.opt.App.MoveBackFolder(); dir != "" {
		return dir, nil
	}
	return s.f.downloads()
}

func (s *session) setMoveBack(dir string) {
	err := s.opt.App.SetMoveBackFolder(dir)
	switch {
	case errors.Is(err, pcapp.ErrPath):
		s.message = &view.Message{Tone: wire.ToneWarning, Text: "Nothing was changed. This folder cannot be used."}
	case err != nil:
		s.opt.Log.Error("window: folder for moving back", "error", err.Error())
		s.message = &view.Message{Tone: wire.ToneWarning, Text: "The folder counts only until TidySafe is closed. It could not be saved.", Details: err.Error()}
	default:
		s.message = nil // the page shows the folder
	}
	s.f.render()
}
