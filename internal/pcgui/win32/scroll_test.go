//go:build windows

package win32

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

// the origin (SF-16): lines added to a log follow the end only while the
// end is in view, and the selection survives.
func TestAppendRichTextFollowsTheEndOnlyWhenInView(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := LoadRichEdit(); err != nil {
		t.Fatal(err)
	}
	re, err := CreateWindow(0, MSFTEDIT_CLASS, "", WS_VSCROLL|ES_MULTILINE|ES_READONLY, 0, 0, 300, 120, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer DestroyWindow(re)

	lines := func(from, to int) string {
		var b strings.Builder
		b.WriteString(`{\rtf1\ansi `)
		for i := from; i < to; i++ {
			fmt.Fprintf(&b, `line %d\par `, i)
		}
		b.WriteString("}")
		return b.String()
	}
	SetRichText(re, lines(0, 50))
	SendMessage(re, WM_VSCROLL, SB_BOTTOM, 0)
	AppendRichText(re, lines(50, 60))
	if !vScrollAtEnd(re) || !strings.Contains(Text(re), "line 59") {
		t.Fatal("at the end, appended lines must stay in view")
	}

	SendMessage(re, WM_VSCROLL, SB_TOP, 0)
	sel := charRange{Min: 2, Max: 6}
	SendMessage(re, EM_EXSETSEL, 0, uintptr(unsafe.Pointer(&sel)))
	SendMessage(re, WM_VSCROLL, SB_TOP, 0)
	AppendRichText(re, lines(60, 70))
	if first := SendMessage(re, EM_GETFIRSTVISIBLELINE, 0, 0); first != 0 {
		t.Fatalf("scrolled up, the view must stay; first visible line %d", first)
	}
	var got charRange
	SendMessage(re, EM_EXGETSEL, 0, uintptr(unsafe.Pointer(&got)))
	if got != sel {
		t.Fatalf("selection %+v, want %+v", got, sel)
	}
	if !strings.Contains(Text(re), "line 69") {
		t.Fatal("the lines must be added")
	}
}
