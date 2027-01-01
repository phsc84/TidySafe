package pcgui

import (
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

// find asks where the values of the proposal stand on the page images (§18.6.3, C245), once for each version of the
// document. The page is there already and does not wait; a failure is only told in the lines below the images.
func (p *waitingPage) find(s *session) {
	if !view.HasPlaces(*p.w) || p.finding || p.st.Places != nil && p.foundIn == p.w.Version {
		return
	}
	p.finding, p.st.Places = true, nil
	ctx, path, version := s.pageCtx, p.path("/places"), p.w.Version
	go func() {
		places := new(wire.Places)
		_, err := s.opt.Mac.Get(ctx, path, places)
		s.f.post(func() {
			p.finding = false
			if ctx.Err() != nil {
				return // the page was left; it asks again when it is shown
			}
			if p.st.PlacesFailed = err != nil; err != nil {
				s.opt.Log.Warn("window: places of the values", "error", err.Error())
				places = nil
			}
			p.st.Places, p.foundIn = places, version
			s.f.render()
		})
	}()
}
