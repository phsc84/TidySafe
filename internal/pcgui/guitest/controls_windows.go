package guitest

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

const manifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <dependency><dependentAssembly>
    <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
  </dependentAssembly></dependency>
</assembly>
`

// actCtx is an ACTCTXW.
type actCtx struct {
	size              uint32
	flags             uint32
	source            *uint16
	processorArch     uint16
	langID            uint16
	assemblyDirectory *uint16
	resourceName      *uint16
	applicationName   *uint16
	module            windows.Handle
}

var (
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procCreateActCtxW    = kernel32.NewProc("CreateActCtxW")
	procActivateActCtx   = kernel32.NewProc("ActivateActCtx")
	procDeactivateActCtx = kernel32.NewProc("DeactivateActCtx")
	procReleaseActCtx    = kernel32.NewProc("ReleaseActCtx")
)

// Thread locks the test to its OS thread and switches common controls 6 on for it, until the test
// ends. Windows belong to the thread that creates them.
func Thread(t testing.TB) {
	t.Helper()
	runtime.LockOSThread()
	path := filepath.Join(t.TempDir(), "controls.manifest")
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := actCtx{source: src}
	ctx.size = uint32(unsafe.Sizeof(ctx))
	h, _, err := procCreateActCtxW.Call(uintptr(unsafe.Pointer(&ctx)))
	if windows.Handle(h) == windows.InvalidHandle {
		t.Fatalf("CreateActCtxW: %v", err)
	}
	var cookie uintptr
	if r, _, err := procActivateActCtx.Call(h, uintptr(unsafe.Pointer(&cookie))); r == 0 {
		t.Fatalf("ActivateActCtx: %v", err)
	}
	t.Cleanup(func() {
		procDeactivateActCtx.Call(0, cookie)
		procReleaseActCtx.Call(h)
		runtime.UnlockOSThread()
	})
}
