//go:build windows

package win32

import (
	"errors"
	"os"
	"runtime"
	"testing"
	"unsafe"
)

const emCanUndo = 0x00C6

func TestReadSecretReturnsUTF8AndClearsTheControl(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	edit, err := CreateWindow(0, "EDIT", "", ES_PASSWORD|ES_AUTOHSCROLL, 0, 0, 200, 24, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer DestroyWindow(edit)

	const secret = "pässwörd 😀 €"
	// EM_REPLACESEL, like typing, so there is something to undo.
	SendMessage(edit, EM_REPLACESEL, 1, uintptr(unsafe.Pointer(UTF16(secret))))
	if r := SendMessage(edit, emCanUndo, 0, 0); r == 0 {
		t.Fatal("test setup: the typed text should be undoable")
	}

	got, err := ReadSecret(edit)
	if err != nil || string(got) != secret {
		t.Fatalf("ReadSecret = %q, %v; want %q", got, err, secret)
	}
	if cap(got) < len(secret) || len(got) != len(secret) {
		t.Fatalf("unexpected length %d (cap %d)", len(got), cap(got))
	}
	if text := Text(edit); text != "" {
		t.Fatalf("the control must be empty afterwards, got %q", text)
	}
	if r := SendMessage(edit, emCanUndo, 0, 0); r != 0 {
		t.Fatal("undo must not bring the secret back")
	}
}

// A lone surrogate, which a paste can put into a field, is refused rather
// than converted: "\uD800a" and "\uD800b" must not give the same password
// . The control is cleared all the same.
func TestReadSecretRefusesALoneSurrogate(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	for name, units := range map[string][]uint16{
		"high surrogate before a letter": {'p', 0xD800, 'a'},
		"high surrogate at the end":      {'p', 'w', 0xD83D},
		"low surrogate alone":            {'p', 0xDE00, 'w'},
		"two high surrogates":            {0xD83D, 0xD83D, 0xDE00},
	} {
		edit, err := CreateWindow(0, "EDIT", "", ES_PASSWORD|ES_AUTOHSCROLL, 0, 0, 200, 24, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		text := append(append([]uint16{}, units...), 0)
		SendMessage(edit, EM_REPLACESEL, 1, uintptr(unsafe.Pointer(&text[0])))
		got, err := ReadSecret(edit)
		if !errors.Is(err, ErrLoneSurrogate) || got != nil {
			t.Errorf("%s: ReadSecret = %q, %v; want ErrLoneSurrogate", name, got, err)
		}
		if n := len(textBuffer(edit)); n != 0 {
			t.Errorf("%s: the control must be empty afterwards, holds %d units", name, n)
		}
		DestroyWindow(edit)
	}
}

// TestReadSecretReadsAnUnmaskedFieldTheSameWay: the typed recovery code is
// a secret in a field without dots; it is read and cleared like a password
// .
func TestReadSecretReadsAnUnmaskedFieldTheSameWay(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	edit, err := CreateWindow(0, "EDIT", "", ES_AUTOHSCROLL, 0, 0, 200, 24, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer DestroyWindow(edit)
	const code = "K7Q2-M9XD-4TPR-8WZN-C3HF-6JBV"
	SendMessage(edit, EM_REPLACESEL, 1, uintptr(unsafe.Pointer(UTF16(code))))

	if got, err := ReadSecret(edit); err != nil || string(got) != code {
		t.Fatalf("ReadSecret = %q, %v; want %q", got, err, code)
	}
	if text := Text(edit); text != "" {
		t.Fatalf("the control must be empty afterwards, got %q", text)
	}
	if r := SendMessage(edit, emCanUndo, 0, 0); r != 0 {
		t.Fatal("undo must not bring the code back")
	}
}

// TestClearSecretCopyLeavesWhatWasCopiedSince uses the real clipboard and
// empties it, so it runs only with TIDYSAFE_CLIPBOARD_TEST=1.
func TestClearSecretCopyLeavesWhatWasCopiedSince(t *testing.T) {
	if os.Getenv("TIDYSAFE_CLIPBOARD_TEST") != "1" {
		t.Skip("uses the clipboard; set TIDYSAFE_CLIPBOARD_TEST=1")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	owner, err := CreateWindow(0, "STATIC", "", 0, 0, 0, 10, 10, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer DestroyWindow(owner)

	seq, err := CopySecret(owner, []byte("SECRET-CODE"))
	if err != nil || seq == 0 {
		t.Fatalf("CopySecret: %d, %v", seq, err)
	}
	if !ClearSecretCopy(owner, seq) || ClipboardSequence() == seq {
		t.Fatal("the code must be taken off the clipboard")
	}

	seq, err = CopySecret(owner, []byte("SECRET-CODE"))
	if err != nil {
		t.Fatal(err)
	}
	if err := CopyText(owner, "something the user copied"); err != nil {
		t.Fatal(err)
	}
	after := ClipboardSequence()
	if ClearSecretCopy(owner, seq) || ClipboardSequence() != after {
		t.Fatal("something copied since must be left alone")
	}
}

func TestEncodeRuneMatchesUTF8(t *testing.T) {
	t.Parallel()
	for _, r := range []rune{'a', 'ä', '€', '😀', 0x7F, 0x80, 0x7FF, 0x800, 0xFFFF, 0x10000, 0x10FFFF} {
		var p [4]byte
		n := encodeRune(p[:], r)
		if want := string(r); string(p[:n]) != want {
			t.Errorf("encodeRune(%U) = % x, want % x", r, p[:n], []byte(want))
		}
	}
}

// TestListViewStructSizes keeps the list view structs at their x64 SDK
// sizes.
func TestListViewStructSizes(t *testing.T) {
	for name, got := range map[string]uintptr{
		"LVITEMW":        unsafe.Sizeof(lvItem{}),
		"LVGROUP":        unsafe.Sizeof(lvGroup{}),
		"LVCOLUMNW":      unsafe.Sizeof(lvColumn{}),
		"LVHITTESTINFO":  unsafe.Sizeof(lvHitTestInfo{}),
		"NMLVCUSTOMDRAW": unsafe.Sizeof(NMLVCustomDraw{}),
		"NMLISTVIEW":     unsafe.Sizeof(NMListView{}),
		"NMLVGETINFOTIP": unsafe.Sizeof(NMLVGetInfoTip{}),
	} {
		want := map[string]uintptr{"LVITEMW": 88, "LVGROUP": 152, "LVCOLUMNW": 56, "LVHITTESTINFO": 24, "NMLVCUSTOMDRAW": 136, "NMLISTVIEW": 64, "NMLVGETINFOTIP": 64}[name]
		if got != want {
			t.Errorf("%s: %d bytes, want %d", name, got, want)
		}
	}
}

// A character outside printable ASCII is found and
// the field keeps its text.
func TestHasNonASCII(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	edit, err := CreateWindow(0, "EDIT", "", ES_PASSWORD|ES_AUTOHSCROLL, 0, 0, 200, 24, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer DestroyWindow(edit)

	for text, want := range map[string]bool{"": false, "plain ASCII ~!": false, "café": true, "tab\there": true, "😀": true} {
		SetText(edit, text)
		if got := HasNonASCII(edit); got != want {
			t.Errorf("HasNonASCII(%q) = %v, want %v", text, got, want)
		}
		if Text(edit) != text {
			t.Errorf("the field must keep %q", text)
		}
	}
}
