package pcgui

import (
	"context"
	"fmt"
	"net/url"

	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

// binPage is §18.6.7.
type binPage struct {
	filterPage // without filters: the selected row and the page
	d          *wire.Bin
}

func (p *binPage) loaded() bool { return p.d != nil }

func (p *binPage) load(s *session) {
	q := url.Values{}
	pageQuery(q, "page", p.n)
	fetch(s, query("/v1/bin", q), func(d wire.Bin) {
		p.d = &d
		p.sorted(wire.ListFilter{}, d.At)
	})
}

func (p *binPage) view(s *session) view.Page {
	if p.d == nil {
		return view.Page{Title: "Bin"}
	}
	return view.Bin(*p.d, s.shell, p.state(s))
}

func (p *binPage) input(s *session, field, value string, done bool) {
	if field == inputSelect+"bin" {
		p.filterPage.input(s, field, value, done)
	}
}

func (p *binPage) act(s *session, a view.Act) {
	if p.d == nil {
		return
	}
	switch a.Name {
	case view.ActPage:
		p.actList(s, a)
	case view.ActRestore:
		r := view.BinSelected(*p.d, a.Arg)
		if r == nil || !r.CanRestore || !wire.FileID(r.FileID) {
			return
		}
		path := "/v1/documents/" + r.FileID
		s.run(action{name: a.Name, path: path + "/restore", body: wire.VersionRequest{Version: r.Version},
			done: func(wire.Done) { s.reload() }, // stay: there may be more to restore
			probe: func(ctx context.Context) (bool, string, error) {
				var d wire.Document
				_, err := s.opt.Mac.Get(ctx, path, &d)
				return err == nil && d.Trash == nil, r.Name + " waits for you again.", err
			}})
	case view.ActEmpty:
		upTo := p.d.UpTo
		what := fmt.Sprintf("All %d documents in it are removed for good. They cannot be restored afterwards.", p.d.At.Total)
		if p.d.At.Total == 1 {
			what = "The document in it is removed for good. It cannot be restored afterwards."
		}
		what += " Originals in the Mac's Trash stay there until you empty it on the Mac."
		if s.running != "" || !s.online() || !p.d.CanEmpty || !s.f.ask("Empty the bin?", what, "Empty bin") {
			return
		}
		s.run(action{name: a.Name, path: "/v1/bin/empty", body: wire.EmptyRequest{UpTo: upTo},
			done: func(wire.Done) { p.n = 1; s.reload() },
			probe: func(ctx context.Context) (bool, string, error) {
				var d wire.Bin
				_, err := s.opt.Mac.Get(ctx, "/v1/bin", &d)
				return err == nil && (d.From == 0 || d.From > upTo), "The bin was emptied.", err
			}})
	}
}
