package pcgui

import (
	"cmp"
	"strings"

	"github.com/phsc84/tidysafe/internal/pcgui/view"
	"github.com/phsc84/tidysafe/internal/wire"

	"github.com/phsc84/safekit/widget"
	"github.com/phsc84/safekit/win32"
)

// grid shows a view.Table in a list view (§18.5). It follows RestoreSafe's table (C136), with sorting,
// check boxes in the header and saved widths.
type grid struct {
	n     *native
	panel *widget.Panel
	hwnd  win32.HWND
	v     view.Table
	rows  string // the keys the items were made for
	// own is set while the user's widths are used; without them the columns share the width.
	own     bool
	fitted  int32
	filling bool // the grid itself changes the list
	extra   int32
	row     int // the cell under the mouse
	col     int
	allOn   bool
}

const (
	minColumnWidth = 90 // of a column that shares the width, in DIPs
	fillRows       = 8  // a table that fills the page shows at least so many
)

func newGrid(n *native, p *widget.Panel, v view.Table) *grid {
	g := &grid{n: n, panel: p, v: v, row: -1, col: -1}
	h, err := win32.CreateWindow(0, win32.WC_LISTVIEW, "",
		win32.WS_CHILD|win32.WS_VISIBLE|win32.WS_TABSTOP|win32.WS_BORDER|win32.LVS_REPORT|win32.LVS_SINGLESEL|win32.LVS_SHOWSELALWAYS,
		0, 0, 0, 0, p.HWND(), 0)
	if err != nil {
		return g
	}
	g.hwnd = h
	p.Adopt(h)
	win32.ListSetupPlain(h, v.Checks)
	win32.SetFont(h, n.w.theme.Fonts.Get(widget.TextBody))
	win32.SetAccessibleName(h, v.Name)
	sc := n.w.theme.Scale
	saved := n.s.opt.App.Columns(v.ID, len(v.Columns))
	g.own = saved != nil
	for i, c := range v.Columns {
		w := cmp.Or(c.Width, minColumnWidth)
		if saved != nil {
			w = saved[i]
		}
		win32.ListInsertColumn(h, i, c.Title, sc.Px(int32(w)), c.Right)
	}
	widget.StyleListHeader(n.w.theme, h, g.header)
	if v.Checks {
		win32.HeaderChecks(win32.ListHeader(h))
	}
	p.TipFunc(h, g.tip)
	return g
}

// set shows the rows of v; the columns are the same.
func (g *grid) set(v view.Table) {
	if g.hwnd == 0 {
		return
	}
	g.filling = true
	defer func() { g.filling = false }()
	g.setTitles(v)
	old := g.v
	g.v = v
	var keys strings.Builder
	for _, r := range v.Rows {
		keys.WriteString(r.Key + "\x00")
	}
	if keys.String() != g.rows || len(old.Rows) != len(v.Rows) || win32.ListItemCount(g.hwnd) != len(v.Rows) {
		g.fillRows(keys.String())
	} else {
		g.changeCells(old.Rows)
	}
	g.setMarks()
	g.fit()
}

// setTitles writes the titles of the columns, with an arrow at the one that sorts.
func (g *grid) setTitles(v view.Table) {
	header := win32.ListHeader(g.hwnd)
	for i, c := range v.Columns {
		title := c.Title
		if c.Sort != "" && c.Sort == v.Sort {
			title += map[bool]string{true: " ▼", false: " ▲"}[v.Desc]
		}
		if now, _ := win32.HeaderItem(header, i); now != title {
			win32.HeaderSetText(header, i, title)
		}
	}
}

// fillRows makes all items anew and stays at the place scrolled to; keys are those of the rows.
func (g *grid) fillRows(keys string) {
	top, page := win32.ListTop(g.hwnd)
	win32.SendMessage(g.hwnd, win32.WM_SETREDRAW, 0, 0)
	win32.ListClear(g.hwnd)
	for i, r := range g.v.Rows {
		win32.ListAddItem(g.hwnd, cellText(r, 0), uintptr(i+1))
		for c := 1; c < len(g.v.Columns); c++ {
			win32.ListSetText(g.hwnd, i, c, cellText(r, c))
		}
	}
	g.rows = keys
	g.scrollTo(top, page)
	win32.SendMessage(g.hwnd, win32.WM_SETREDRAW, 1, 0)
	win32.Invalidate(g.hwnd)
}

// changeCells writes the cells that differ from old, which has the same rows.
func (g *grid) changeCells(old []view.Line) {
	changed := false
	for i, r := range g.v.Rows {
		for c := range g.v.Columns {
			if cellText(r, c) != cellText(old[i], c) {
				win32.ListSetText(g.hwnd, i, c, cellText(r, c))
			}
			changed = changed || c < len(r.Cells) && c < len(old[i].Cells) && r.Cells[c] != old[i].Cells[c]
		}
	}
	if changed {
		win32.Invalidate(g.hwnd)
	}
}

// setMarks selects the chosen row and sets the check marks, that of the header, too.
func (g *grid) setMarks() {
	v := g.v
	can, checked := 0, 0
	for i, r := range v.Rows {
		if r.Key == v.Selected && win32.ListSelected(g.hwnd) != i {
			win32.ListSelect(g.hwnd, i)
		}
		if !v.Checks {
			continue
		}
		if !r.Checkable {
			win32.ListHideCheck(g.hwnd, i)
			continue
		}
		can++
		if r.Checked {
			checked++
		}
		win32.ListSetChecked(g.hwnd, i, r.Checked)
	}
	if i := win32.ListSelected(g.hwnd); i >= 0 && (i >= len(v.Rows) || v.Rows[i].Key != v.Selected) {
		win32.ListDeselect(g.hwnd, i)
	}
	if v.Checks {
		g.allOn = can > 0 && checked == can
		win32.HeaderSetCheck(win32.ListHeader(g.hwnd), can > 0, g.allOn)
	}
}

func (g *grid) scrollTo(top, page int) {
	if n := len(g.v.Rows); n > 0 && top > 0 {
		win32.ListShow(g.hwnd, min(top+max(page-1, 0), n-1))
		win32.ListShow(g.hwnd, min(top, n-1))
	}
}

func cellText(r view.Line, col int) string {
	if col >= len(r.Cells) {
		return ""
	}
	return r.Cells[col].Text
}

// size is the height the grid needs: its rows, at most Max.
func (g *grid) size(int32) int32 {
	n := len(g.v.Rows)
	if g.v.Max > 0 {
		n = min(n, g.v.Max)
	}
	if g.v.Fill {
		n = fillRows
	}
	sc := g.n.w.theme.Scale
	border := 2 * win32.SystemMetric(win32.SM_CXBORDER, uint32(sc))
	h := win32.ListViewHeight(g.hwnd, max(n, 1)) + border + sc.Px(2) + g.extra
	if win32.Style(g.hwnd)&win32.WS_HSCROLL != 0 {
		h += win32.SystemMetric(win32.SM_CXVSCROLL, uint32(sc))
	}
	return h
}

func (g *grid) place(r win32.Rect) {
	win32.SetWindowPos(g.hwnd, r)
	g.fit()
	g.fit() // again if the new widths made a scroll bar go, else the columns stay too narrow (C233)
}

// fit shares the width among the columns that fill, unless the user has set widths.
func (g *grid) fit() {
	width := win32.ClientRect(g.hwnd).Width()
	if g.own || width <= 0 || width == g.fitted {
		return
	}
	g.fitted = width
	sc := g.n.w.theme.Scale
	fixed, parts := int32(0), 0
	for _, c := range g.v.Columns {
		fixed += sc.Px(int32(c.Width))
		parts += c.Fill
	}
	least := sc.Px(minColumnWidth)
	small := map[int]bool{} // columns that get the least width; the others share what is left
	for again := true; again && parts > 0; {
		again = false
		for i, c := range g.v.Columns {
			if c.Fill > 0 && !small[i] && (width-fixed)*int32(c.Fill)/int32(parts) < least {
				small[i], again = true, true
				fixed += least
				parts -= c.Fill
				break
			}
		}
	}
	for i, c := range g.v.Columns {
		w := sc.Px(int32(c.Width))
		switch {
		case small[i]:
			w = least
		case c.Fill > 0:
			w = (width - fixed) * int32(c.Fill) / int32(parts)
		}
		win32.ListSetColumnWidth(g.hwnd, i, w)
	}
}

// header gets what the user does with the column titles.
func (g *grid) header(code uint32) {
	switch code {
	case win32.HDN_BEGINTRACK:
		g.n.s.open = true
	case win32.HDN_ENDTRACK, win32.HDN_DIVIDERDBLCLICK:
		g.n.s.open = false
		g.n.w.post(g.saveWidths) // the list takes the width over after this
	case win32.HDN_ITEMSTATEICONCLICK:
		on := map[bool]string{true: "1"}[!g.allOn]
		for _, r := range g.v.Rows {
			if r.Checkable {
				g.n.s.input(inputCheck+r.Key, on, true)
			}
		}
	case 0:
		const reset = 1
		if g.n.menu(win32.CursorPos(), []win32.MenuItem{{ID: reset, Text: "Reset column widths"}}) == reset {
			g.own, g.fitted = false, 0
			g.n.s.opt.App.SetColumns(g.v.ID, nil)
			g.fit()
		}
	}
}

func (g *grid) saveWidths() {
	if !win32.IsWindow(g.hwnd) {
		return
	}
	var w []int
	for i := range g.v.Columns {
		w = append(w, int(g.n.w.theme.Scale.Dip(win32.ListColumnWidth(g.hwnd, i))))
	}
	g.own = true
	g.n.s.opt.App.SetColumns(g.v.ID, w)
}

func (g *grid) line(i int) *view.Line {
	if i < 0 || i >= len(g.v.Rows) {
		return nil
	}
	return &g.v.Rows[i]
}

func (g *grid) notify(hdr *win32.NMHdr) uintptr {
	switch hdr.Code {
	case win32.NM_CUSTOMDRAW:
		return g.draw(win32.ListDrawOf(hdr))
	case win32.LVN_ITEMCHANGED:
		c := win32.ListChangeOf(hdr)
		r := g.line(int(c.Item))
		if g.filling || r == nil || c.Changed&win32.LVIF_STATE == 0 {
			return 0
		}
		if (c.NewState^c.OldState)&win32.LVIS_STATEIMAGEMASK != 0 {
			g.checked(int(c.Item), r)
		}
		if c.NewState&win32.LVIS_SELECTED != 0 && c.OldState&win32.LVIS_SELECTED == 0 {
			g.n.s.input(inputSelect+g.v.ID, r.Key, true)
		}
	case win32.LVN_COLUMNCLICK:
		if i := int(win32.ListChangeOf(hdr).SubItem); i >= 0 && i < len(g.v.Columns) && g.v.Columns[i].Sort != "" {
			g.n.s.input(inputSort+g.v.ID, g.v.Columns[i].Sort, true)
		}
	case win32.NM_DBLCLK:
		g.open(int(win32.ListChangeOf(hdr).Item))
	case win32.LVN_HOTTRACK:
		c := win32.ListChangeOf(hdr)
		if row, col := int(c.Item), int(c.SubItem); row != g.row || col != g.col {
			g.row, g.col = row, col
			g.panel.PopTip()
		}
	}
	return 0
}

func (g *grid) checked(i int, r *view.Line) {
	on := win32.ListChecked(g.hwnd, i)
	if !r.Checkable {
		g.filling = true
		win32.ListHideCheck(g.hwnd, i)
		g.filling = false
		return
	}
	if on != r.Checked {
		g.n.s.input(inputCheck+r.Key, map[bool]string{true: "1"}[on], true)
	}
}

// open is a double click or Enter.
func (g *grid) open(i int) {
	if r := g.line(i); r != nil && r.Open != nil && g.n.cur.online {
		g.n.s.act(*r.Open)
	}
}

// menu is the context menu of the selected row.
func (g *grid) menu(at win32.Point) {
	i := win32.ListSelected(g.hwnd)
	r := g.line(i)
	if r == nil {
		return
	}
	if at.X == -1 && at.Y == -1 { // the keyboard
		c := win32.ListSubItemRect(g.hwnd, i, 0)
		at = win32.ClientToScreen(g.hwnd, win32.Point{X: c.Left + 20, Y: c.Bottom})
	}
	buttons := view.RowMenu(*r)
	var items []win32.MenuItem
	for k, b := range buttons {
		items = append(items, win32.MenuItem{ID: uint16(k + 1), Text: b.Text, Disabled: b.Disabled || b.Act.Name == view.ActGo && !g.n.cur.online})
	}
	if len(items) == 0 {
		return
	}
	if k := int(g.n.menu(at, items)); k > 0 && k <= len(buttons) {
		g.n.s.act(buttons[k-1].Act)
	}
}

// tip is what is cut off in the cell under the mouse, and what else there is to say about it.
func (g *grid) tip() string {
	row, col := win32.ListCell(g.hwnd, win32.ScreenToClient(g.hwnd, win32.CursorPos()))
	r := g.line(row)
	if r == nil || col < 0 || col >= len(r.Cells) {
		return ""
	}
	c := r.Cells[col]
	var out []string
	w, _ := g.n.w.theme.Fonts.Measure(c.Text, widget.TextBody)
	room := win32.ListColumnWidth(g.hwnd, col) - g.n.w.theme.Scale.Px(12)
	if col == 0 && g.v.Checks {
		room -= g.n.w.theme.Scale.Px(20)
	}
	if w > room {
		out = append(out, c.Text)
	}
	if c.Tip != "" {
		out = append(out, c.Tip)
	}
	return strings.Join(out, "\n")
}

func (g *grid) draw(cd *win32.NMLVCustomDraw) uintptr {
	t := g.n.w.theme
	switch cd.DrawStage {
	case win32.CDDS_PREPAINT:
		return win32.CDRF_NOTIFYITEMDRAW
	case win32.CDDS_ITEMPREPAINT:
		return win32.CDRF_NOTIFYSUBITEMDRAW
	case win32.CDDS_ITEMPREPAINT | win32.CDDS_SUBITEM:
		cd.ClrText = uint32(t.Palette.Text)
		style := widget.TextBody
		if r, col := g.line(int(cd.ItemParam)-1), int(cd.SubItem); r != nil && col < len(r.Cells) {
			c := r.Cells[col]
			cd.ClrText = uint32(toneColor(t.Palette, c.Tone, c.Quiet))
			if c.Strong {
				style = widget.TextStrong
			}
		}
		win32.SelectFont(cd.HDC, t.Fonts.Get(style))
		return win32.CDRF_NEWFONT
	}
	return win32.CDRF_DODEFAULT
}

func toneColor(p widget.Palette, t wire.Tone, quiet bool) widget.Color {
	switch t {
	case wire.ToneOK:
		return p.Success
	case wire.ToneWarning:
		return p.Warning
	case wire.ToneCritical:
		return p.Error
	}
	if quiet {
		return p.TextSecondary
	}
	return p.Text
}
