package pcgui

import (
	"fmt"
	"image"
	"strings"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"
)

// builder makes the controls of a list of blocks. A page with the same signature is changed in place
// by its updates, so the focus, the caret and the selection stay.
type builder struct {
	n       *native
	fns     map[uint16]func(code uint16)
	next    uint16
	updates []func(view.Block)
	focus   map[string]win32.HWND // key → control
	keys    map[win32.HWND]string
	fields  map[win32.HWND]*input
	grids   map[win32.HWND]*grid
	fill    *grid
	pages   *widget.PageView
	pagesH  int32 // height of the page images in pixels
}

func newBuilder(n *native, first uint16) *builder {
	return &builder{n: n, next: first, fns: map[uint16]func(uint16){}, focus: map[string]win32.HWND{}, keys: map[win32.HWND]string{},
		fields: map[win32.HWND]*input{}, grids: map[win32.HWND]*grid{}}
}

// id returns a new control ID whose commands f gets.
func (b *builder) id(f func(code uint16)) uint16 {
	b.next++
	b.fns[b.next] = f
	return b.next
}

func (b *builder) command(id, code uint16) {
	if f := b.fns[id]; f != nil {
		f(code)
	}
}

func (b *builder) named(key string, h win32.HWND) {
	b.focus[key] = h
	b.keys[h] = key
}

// signature tells whether two pages have the same controls.
func signature(blocks []view.Block) string {
	var s strings.Builder
	buttons := func(list []view.Button) {
		for _, b := range list {
			fmt.Fprintf(&s, "%s%t%t%t,", b.ID, b.Link, b.Label, b.Primary)
		}
	}
	var walk func(blocks []view.Block)
	walk = func(blocks []view.Block) {
		for _, b := range blocks {
			fmt.Fprintf(&s, "%T:", b)
			switch b := b.(type) {
			case view.Text:
				fmt.Fprint(&s, b.ID, b.Tone, b.Style)
			case view.Card:
				fmt.Fprint(&s, b.ID, "{")
				walk(b.Blocks)
				s.WriteString("}")
			case view.Fold:
				fmt.Fprint(&s, b.ID, b.Open, "{")
				if b.Open {
					walk(b.Blocks)
				}
				s.WriteString("}")
			case view.Split:
				fmt.Fprint(&s, b.Share, "{")
				walk(b.Left)
				s.WriteString("|")
				walk(b.Right)
				s.WriteString("}")
			case view.Facts:
				s.WriteString(b.ID)
				for _, r := range b.Rows {
					fmt.Fprintf(&s, "%s%t", r.Name, r.Strong)
					buttons(r.Buttons)
				}
			case view.Row:
				s.WriteString(b.ID)
				buttons(b.Items)
				s.WriteString("|")
				buttons(b.Right)
			case view.Form:
				s.WriteString(b.ID)
				for _, f := range b.Fields {
					fmt.Fprint(&s, f.ID, f.Label, f.Kind, len(f.Suggest) > 0, ",")
				}
			case view.Filters:
				for _, l := range b.Lines {
					for _, f := range l {
						fmt.Fprint(&s, f.ID, f.Kind, ",")
					}
				}
				fmt.Fprint(&s, b.Clear != nil)
			case view.Images:
				fmt.Fprint(&s, b.Paths)
			case view.Editor:
				s.WriteString(b.ID)
			case view.Table:
				fmt.Fprint(&s, b.ID, b.Checks, b.Fill)
				for _, c := range b.Columns {
					s.WriteString(c.ID + ",")
				}
			}
			s.WriteString(";")
		}
	}
	walk(blocks)
	return s.String()
}

// update gives the controls the values of blocks, which have the same signature.
func (b *builder) update(blocks []view.Block) {
	i := 0
	view.Walkthrough(blocks, func(bl view.Block) {
		if i < len(b.updates) {
			b.updates[i](bl)
		}
		i++
	})
}

const blockGap = 10

// blocks adds the controls of the blocks to st. Every block adds exactly one update, in the order of
// view.Walkthrough.
func (b *builder) blocks(st *stack, list []view.Block) {
	for i, bl := range list {
		gap := int32(blockGap)
		if i == 0 {
			gap = 0
		}
		switch bl := bl.(type) {
		case view.Text:
			b.text(st, gap, bl)
		case view.Card:
			b.card(st, gap, bl)
		case view.Facts:
			b.facts(st, gap, bl)
		case view.Row:
			b.row(st, gap, bl)
		case view.Form:
			b.form(st, gap, bl)
		case view.Filters:
			b.filters(st, gap, bl)
		case view.Table:
			b.table(st, gap, bl)
		case view.Fold:
			b.fold(st, gap, bl)
		case view.Split:
			b.split(st, gap, bl)
		case view.Images:
			b.images(st, gap, bl)
		case view.Editor:
			b.editor(st, gap, bl)
		}
	}
}

func textStyle(s view.Style) widget.TextStyle {
	return map[view.Style]widget.TextStyle{view.Small: widget.TextSmall, view.Strong: widget.TextStrong, view.Mono: widget.TextMono}[s]
}

// toneGlyph is the sign of a tone with the word screen readers say.
func toneGlyph(p widget.Palette, t wire.Tone) (widget.Glyph, widget.Color, string) {
	switch t {
	case wire.ToneOK:
		return widget.GlyphCheck, p.Success, "Done"
	case wire.ToneWarning:
		return widget.GlyphWarning, p.Warning, "Warning"
	case wire.ToneCritical:
		return widget.GlyphError, p.Error, "Problem"
	}
	return widget.GlyphInfo, p.AccentText, "Note"
}

func (b *builder) text(st *stack, gap int32, v view.Text) {
	pal := b.n.w.theme.Palette
	c := st.text(v.Text, textStyle(v.Style), toneColor(pal, wire.ToneNone, v.Quiet))
	var r *row
	if v.Tone == wire.ToneNone {
		r = st.add(gap, 0, c)
	} else {
		g, color, name := toneGlyph(pal, v.Tone)
		i, _ := st.icon(g, color, name)
		r = st.add(gap, lineHeight, i, c)
	}
	st.show(r, v.Text != "")
	b.updates = append(b.updates, func(bl view.Block) {
		text := bl.(view.Text).Text
		setText(c.hwnd, text)
		st.show(r, text != "")
	})
}

// images shows the pages of a document. How far they are scrolled belongs to the window.
func (b *builder) images(st *stack, gap int32, v view.Images) {
	b.updates = append(b.updates, func(view.Block) {})
	n := b.n
	if key := strings.Join(v.Paths, " "); n.pics == nil || n.picsKey != key {
		n.freePics()
		n.pics, n.picsKey = widget.NewPictures(len(v.Paths)), key
	}
	pics := n.pics
	p, err := widget.NewPageView(n.w.theme, st.panel.HWND(), uintptr(b.id(nil)), pics)
	if err != nil {
		return
	}
	st.panel.Adopt(p.HWND())
	b.pages = p
	b.named(v.ID, p.HWND())
	p.Need = func(i int) {
		n.s.picture(v.Paths[i], func(img image.Image) {
			pics.Set(i, img)
			if n.bodyB != nil && n.bodyB.pages != nil && n.pics == pics {
				n.bodyB.pages.Refresh()
			}
		})
	}
	st.add(gap, 0, cell{hwnd: p.HWND(), fill: true, size: func(int32) int32 { return b.pagesH }})
}

// editor is a text of many lines, read only.
func (b *builder) editor(st *stack, gap int32, v view.Editor) {
	h := st.panel.Edit(win32.ES_MULTILINE|win32.ES_READONLY|win32.WS_VSCROLL, widget.TextMono, uintptr(b.id(nil)))
	win32.SendMessage(h, win32.EM_SETLIMITTEXT, 1<<20, 0)
	win32.SetAccessibleName(h, "Data")
	win32.SetText(h, v.Value)
	b.named(v.ID, h)
	st.add(gap, 0, cell{hwnd: h, fill: true, height: int32(v.Lines)*16 + 8})
	b.updates = append(b.updates, func(bl view.Block) { setText(h, bl.(view.Editor).Value) })
}

func setText(h win32.HWND, text string) {
	if win32.Text(h) != text {
		win32.SetText(h, text)
	}
}

// inner makes a panel with a border and returns its stack and the cell that holds it.
func (b *builder) inner(st *stack) (*stack, cell) {
	t := b.n.w.theme
	p, err := widget.NewPanel(t, st.panel.HWND(), 0, widget.PanelStyle{Back: t.Palette.Surface, Outer: st.panel.Back(), Card: true})
	if err != nil {
		return b.n.newStack(st.panel), cell{fill: true}
	}
	st.panel.Adopt(p.HWND())
	p.OnCommand, p.OnNotify = b.command, b.notify
	in := b.n.newStack(p)
	pad := func() int32 { return t.Scale.Px(widget.CardPadding) }
	return in, cell{hwnd: p.HWND(), fill: true, size: func(w int32) int32 { return in.height(w-2*pad()) + 2*pad() },
		place: func(r win32.Rect) {
			win32.SetWindowPos(p.HWND(), r)
			in.place(pad(), pad(), r.Width()-2*pad())
		}}
}

func (b *builder) card(st *stack, gap int32, v view.Card) {
	pal := b.n.w.theme.Palette
	in, c := b.inner(st)
	st.add(gap+2, 0, c)
	if v.Title == "" {
		b.updates = append(b.updates, func(view.Block) {})
		b.blocks(in, v.Blocks)
		return
	}
	title := cell{hwnd: in.panel.Label(v.Title, widget.TextStrong, pal.Text), auto: true, pad: 4, style: widget.TextStrong}
	count := cell{hwnd: in.panel.Label("", widget.TextStrong, pal.AccentText), auto: true, optional: true, pad: 4, style: widget.TextStrong}
	quiet := cell{hwnd: in.panel.Label(v.Quiet, widget.TextBody, pal.TextSecondary), fill: true, style: widget.TextBody}
	set := func(v view.Card) {
		setText(title.hwnd, v.Title)
		n := ""
		if v.Count > 0 {
			n = fmt.Sprint(v.Count)
		}
		setText(count.hwnd, n)
		setText(quiet.hwnd, v.Quiet)
	}
	set(v)
	in.add(0, lineHeight, title, count, quiet)
	b.updates = append(b.updates, func(bl view.Block) { set(bl.(view.Card)) })
	if len(v.Blocks) > 0 {
		in.add(blockGap-2, 0)
	}
	b.blocks(in, v.Blocks)
}

const factName = 124

func (b *builder) facts(st *stack, gap int32, v view.Facts) {
	pal := b.n.w.theme.Palette
	var sets []func(view.Fact)
	for i, f := range v.Rows {
		style := widget.TextBody
		if f.Strong {
			style = widget.TextStrong
		}
		name := cell{hwnd: st.panel.Paragraph(f.Name, widget.TextBody, pal.TextSecondary), dip: factName, style: widget.TextBody, wrap: true}
		h := st.panel.Quote(view.Dash(f.Text), style, toneColor(pal, f.Tone, f.Text == ""))
		win32.SetAccessibleName(h, f.Name)
		t, lines := b.n.w.theme, lineCounter(h, b.n.w.theme)
		text := cell{hwnd: h, fill: true, size: func(w int32) int32 {
			_, line := t.Fonts.Measure("Ag", style)
			return lines(max(w, t.Scale.Px(40)))*line + t.Scale.Px(1)
		}}
		cells := []cell{name, text}
		var bs []func(view.Button)
		for _, bt := range f.Buttons {
			c, set := b.button(st, bt)
			c.top = true
			cells, bs = append(cells, c), append(bs, set)
		}
		g := int32(4)
		if i == 0 {
			g = gap
		}
		st.add(g, lineHeight, cells...)
		color := toneColor(pal, f.Tone, f.Text == "")
		sets = append(sets, func(f view.Fact) {
			setText(h, view.Dash(f.Text))
			if c := toneColor(pal, f.Tone, f.Text == ""); c != color {
				color = c
				st.panel.SetColor(h, c)
			}
			for i, set := range bs {
				set(f.Buttons[i])
			}
		})
	}
	b.updates = append(b.updates, func(bl view.Block) {
		for i, f := range bl.(view.Facts).Rows {
			sets[i](f)
		}
	})
}

// button makes a button or a label and returns its cell and how to change it.
func (b *builder) button(st *stack, v view.Button) (cell, func(view.Button)) {
	t := b.n.w.theme
	if v.Label {
		c := cell{hwnd: st.panel.Label(v.Text, widget.TextBody, t.Palette.TextSecondary), auto: true, pad: 4, style: widget.TextBody, height: lineHeight - 2}
		return c, func(v view.Button) { setText(c.hwnd, v.Text) }
	}
	act := v.Act
	id := uintptr(b.id(func(code uint16) {
		if code == win32.BN_CLICKED {
			b.n.s.act(act)
		}
	}))
	c := cell{auto: true, style: widget.TextBody, pad: 28, height: widget.ButtonHeight}
	escape := func(s string) string { return strings.ReplaceAll(s, "&", "&&") }
	switch {
	case v.Link:
		c.hwnd, c.pad, c.height = st.panel.LinkButton(v.Text, id), 2*widget.LinkPadding+2, lineHeight
		escape = func(s string) string { return s }
	case v.Primary:
		c.hwnd = st.panel.PrimaryButton(escape(v.Text), id)
	default:
		c.hwnd = st.panel.Button(escape(v.Text), id)
	}
	if v.Link {
		c.raw = true
	}
	b.named(v.ID, c.hwnd)
	set := func(v view.Button) {
		act = v.Act
		setText(c.hwnd, escape(v.Text))
		if on := !v.Disabled && (v.Offline || b.n.cur.online); on != win32.IsEnabled(c.hwnd) {
			win32.Enable(c.hwnd, on)
		}
		st.panel.Tip(c.hwnd, v.Tip)
	}
	set(v)
	return c, set
}

func (b *builder) row(st *stack, gap int32, v view.Row) {
	var cells []cell
	var sets []func(view.Button)
	for _, bt := range v.Items {
		c, set := b.button(st, bt)
		cells, sets = append(cells, c), append(sets, set)
	}
	cells = append(cells, cell{fill: true})
	for _, bt := range v.Right {
		c, set := b.button(st, bt)
		cells, sets = append(cells, c), append(sets, set)
	}
	st.add(gap, lineHeight, cells...)
	b.updates = append(b.updates, func(bl view.Block) {
		v := bl.(view.Row)
		for i, bt := range v.Items {
			sets[i](bt)
		}
		for i, bt := range v.Right {
			sets[len(v.Items)+i](bt)
		}
	})
}

func (b *builder) table(st *stack, gap int32, v view.Table) {
	g := newGrid(b.n, st.panel, v)
	b.grids[g.hwnd] = g
	b.named(v.ID, g.hwnd)
	if v.Fill {
		b.fill = g
	}
	g.set(v)
	st.add(gap, 0, cell{hwnd: g.hwnd, fill: true, size: g.size, place: g.place})
	b.updates = append(b.updates, func(bl view.Block) { g.set(bl.(view.Table)) })
}

func (b *builder) fold(st *stack, gap int32, v view.Fold) {
	id := v.ID
	e, err := widget.NewExpander(b.n.w.theme, st.panel.HWND(), st.panel.Back(), uintptr(b.id(nil)))
	if err != nil {
		b.updates = append(b.updates, func(view.Block) {})
		return
	}
	st.panel.Adopt(e.HWND())
	e.Set(v.Title, v.Open)
	e.OnToggle = func(bool) { b.n.s.act(view.Act{Name: view.ActFold, Arg: id}) }
	b.named(id, e.HWND())
	st.add(gap, 26, cell{hwnd: e.HWND(), fill: true, height: 26})
	b.updates = append(b.updates, func(bl view.Block) {
		if v := bl.(view.Fold); e.Open() != v.Open {
			e.Set(v.Title, v.Open)
		}
	})
	if v.Open {
		b.blocks(st, v.Blocks)
	}
}

const (
	splitMin = 700 // narrower, the two columns stand below each other
	splitGap = 14
)

func (b *builder) split(st *stack, gap int32, v view.Split) {
	t := b.n.w.theme
	b.updates = append(b.updates, func(view.Block) {})
	left, right := b.n.newStack(st.panel), b.n.newStack(st.panel)
	b.blocks(left, v.Left)
	b.blocks(right, v.Right)
	beside := func(w int32) (lw, rw int32, ok bool) {
		if t.Scale.Dip(w) < splitMin {
			return w, w, false
		}
		lw = (w - t.Scale.Px(splitGap)) * int32(v.Share) / 100
		return lw, w - t.Scale.Px(splitGap) - lw, true
	}
	pinned := b.pages != nil
	// The page images get what the window leaves, below each other a fixed height.
	fit := func(lw int32, ok bool) {
		if !pinned {
			return
		}
		b.pagesH = 0
		if ok {
			view := win32.WindowRect(b.n.body.HWND()).Height() - t.Scale.Px(widget.ContentPaddingY)
			b.pagesH = view - left.height(lw)
		}
		b.pagesH = max(b.pagesH, t.Scale.Px(260))
	}
	st.add(gap, 0, cell{fill: true, size: func(w int32) int32 {
		lw, rw, ok := beside(w)
		fit(lw, ok)
		if !ok {
			return left.height(lw) + t.Scale.Px(splitGap) + right.height(rw)
		}
		return max(left.height(lw), right.height(rw))
	}, place: func(r win32.Rect) {
		lw, rw, ok := beside(r.Width())
		fit(lw, ok)
		top := r.Top
		if pinned && ok { // the images stay in sight while the right side scrolls
			top = max(min(max(r.Top, 0), r.Bottom-left.height(lw)), r.Top)
		}
		h := left.place(r.Left, top, lw)
		if !ok {
			right.place(r.Left, r.Top+h+t.Scale.Px(splitGap), rw)
			return
		}
		right.place(r.Left+lw+t.Scale.Px(splitGap), r.Top, rw)
	}})
}

func (b *builder) notify(hdr *win32.NMHdr) uintptr {
	if g := b.grids[hdr.HwndFrom]; g != nil {
		return g.notify(hdr)
	}
	return 0
}
