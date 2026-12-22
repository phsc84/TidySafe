package pipeline

import (
	"net"
	"os"
	"testing"
)

// TestListenerUID: S17 reads who listens on a port from the kernel, without root (C123).
func TestListenerUID(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	c, err := net.Dial("tcp4", l.Addr().String()) // a connection of the same port must not confuse it
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if uid, ok, err := listenerUID(port); err != nil || !ok || uid != os.Getuid() {
		t.Errorf("listener on port %d: uid %d, %v, %v; want %d", port, uid, ok, err, os.Getuid())
	}
	l.Close()
	if uid, ok, err := listenerUID(port); err != nil || ok {
		t.Errorf("after closing: uid %d, %v, %v; want nobody", uid, ok, err)
	}
	// A listener of another user: launchd's SSH port, open on every Mac that runs these tests over SSH.
	if uid, ok, err := listenerUID(22); err != nil || !ok || uid != 0 {
		t.Errorf("listener on port 22: uid %d, %v, %v; want root", uid, ok, err)
	}
}
