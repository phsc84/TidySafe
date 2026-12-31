package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const allowedUID = 501

// rw is an in-memory connection: the request to read and a buffer for the response.
type rw struct {
	io.Reader
	out bytes.Buffer
}

func (c *rw) Write(p []byte) (int, error) { return c.out.Write(p) }

func testServer(h Handler) *Server {
	return &Server{allowed: map[int]bool{allowedUID: true}, handle: h, timeout: time.Second}
}

func roundTrip(t *testing.T, s *Server, req string, peer Peer) Response {
	t.Helper()
	c := &rw{Reader: strings.NewReader(req)}
	s.serveConn(c, peer)
	var resp Response
	if err := json.Unmarshal(c.out.Bytes(), &resp); err != nil {
		t.Fatalf("response %q: %v", c.out.String(), err)
	}
	if !bytes.HasSuffix(c.out.Bytes(), []byte("\n")) {
		t.Error("response is not newline-terminated (NDJSON)")
	}
	return resp
}

func echo(_ context.Context, c Command) (any, error) {
	return map[string]any{"cmd": c.Name, "actor": c.Peer.ActorID()}, nil
}

func TestDecodeRequest(t *testing.T) {
	fid := strings.Repeat("ab", 32)
	good := []string{
		`{"id":"c1","cmd":"status"}`,
		`{"id":"c1","cmd":"status","args":{}}`,
		`{"cmd":"reload","args":null}`,
		`{"id":"c2","cmd":"undo","args":{"target":"1045"}}`,
		`{"id":"c2","cmd":"undo","args":{"target":"` + fid + `"}}`,
		`{"id":"c3","cmd":"retry","args":{"file_id":"` + fid + `"}}`,
		`{"id":"c4","cmd":"run_once","args":{"dry_run":true}}`,
		`{"id":"c5","cmd":"resolve","args":{"review_id":"rv-000231","action":"approve","version":2}}`,
		`{"id":"c6","cmd":"ingest_intent","args":{"src_name":"a.pdf","size":3,"file_id":"` + fid + `","dst_name":"a.pdf"}}`,
		`{"id":"c7","cmd":"ingest_hello","args":{"version":"v0.1-3-gabc","source_ok":true}}`,
		`{"id":"c8","cmd":"ingest_result","args":{"intent_seq":7,"status":"failed","error":"copy"}}`,
		`{"id":"c10","cmd":"ingest_discarded","args":{"done_path":"_ingested/2026-12/a.pdf","status":"trashed"}}`,
		`{"id":"c9","cmd":"ingest_deferred","args":{"src_name":"a.pdf","reason":"not_downloaded"}}`,
		`{"id":"c11","cmd":"ingest_heartbeat","args":{"pending":1,"not_downloaded":0,"left":2,"blocked":true}}`,
		`{"id":"c12","cmd":"ingest_wait","args":{"max_ms":30000}}`,
	}
	for _, g := range []string{
		`{"cmd":"ingest_intent","args":{"src_name":"../a.pdf","size":3,"file_id":"` + fid + `","dst_name":"a.pdf"}}`,
		`{"cmd":"ingest_intent","args":{"src_name":"a.pdf","size":3,"file_id":"` + fid + `","dst_name":".."}}`,
		`{"cmd":"ingest_result","args":{"intent_seq":7,"status":"great"}}`,
		`{"cmd":"ingest_result","args":{"status":"ok"}}`,
		`{"cmd":"ingest_result","args":{"intent_seq":7,"status":"failed","error":"No space: /Users/x"}}`,
		`{"cmd":"ingest_deferred","args":{"src_name":"a.pdf","reason":"why"}}`,
		`{"cmd":"ingest_discarded","args":{"done_path":"_ingested/2026-12/a.pdf","status":"deleted"}}`,
		`{"cmd":"ingest_discarded","args":{"status":"trashed"}}`,
		`{"cmd":"ingest_heartbeat","args":{"pending":-1}}`,
		`{"cmd":"ingest_heartbeat","args":{"left":-1}}`,
		`{"cmd":"ingest_wait","args":{}}`,
		`{"cmd":"ingest_wait","args":{"max_ms":30001}}`,
	} {
		if _, err := decodeRequest([]byte(g)); err == nil || err.Code != CodeBadRequest {
			t.Errorf("accepted: %s", g)
		}
	}
	for _, g := range good {
		if _, err := decodeRequest([]byte(g)); err != nil {
			t.Errorf("%s: %v", g, err)
		}
	}
	bad := []string{
		`not json`,
		`{"id":"c1","cmd":"explode"}`,
		`{"id":"c1","cmd":"status","extra":1}`,
		`{"id":"c1","cmd":"status","args":{"verbose":true}}`,
		`{"id":"c1","cmd":"undo","args":{"target":"0"}}`,
		`{"id":"c1","cmd":"undo","args":{"target":"../x"}}`,
		`{"id":"c1","cmd":"undo","args":{}}`,
		`{"id":"c1","cmd":"retry","args":{"file_id":"ABC"}}`,
		`{"id":"c1","cmd":"retry","args":{"file_id":"` + fid + `","more":1}}`,
		`{"id":"c1","cmd":"index_archive","args":{"limit":-1}}`,
		`{"id":"c1","cmd":"resolve","args":{"review_id":"rv-1","action":"approve","version":1}}`,
		`{"id":"c1","cmd":"resolve","args":{"review_id":"rv-000001","action":"delete","version":1}}`,
		`{"id":"c1","cmd":"resolve","args":{"review_id":"rv-000001","action":"approve"}}`,
		`{"id":"bad id with spaces","cmd":"status"}`,
		`{"id":"c1","cmd":"status"}{"id":"c2","cmd":"status"}`,
	}
	for _, b := range bad {
		if _, err := decodeRequest([]byte(b)); err == nil || err.Code != CodeBadRequest {
			t.Errorf("%s: %v, want bad_request", b, err)
		}
	}
	cmd, _ := decodeRequest([]byte(`{"id":"c2","cmd":"undo","args":{"target":"1045"}}`))
	if a, ok := cmd.Args.(*UndoArgs); !ok || a.Target != "1045" {
		t.Errorf("typed args = %#v", cmd.Args)
	}
}

func TestServeConn(t *testing.T) {
	var calls atomic.Int32
	s := testServer(func(ctx context.Context, c Command) (any, error) {
		calls.Add(1)
		return echo(ctx, c)
	})
	resp := roundTrip(t, s, `{"id":"c1","cmd":"status"}`+"\n", Peer{UID: allowedUID})
	if !resp.OK || resp.ID != "c1" || string(resp.Result) != `{"actor":"uid:501","cmd":"status"}` {
		t.Errorf("ok response = %+v %s", resp, resp.Result)
	}
	// Forbidden peers are refused before the request is interpreted; the handler never runs.
	for _, peer := range []Peer{{UID: 0}, {UID: 502}, {UID: -1}} {
		resp = roundTrip(t, s, `{"id":"c1","cmd":"status"}`+"\n", peer)
		if resp.OK || resp.Error == nil || resp.Error.Code != CodeForbidden {
			t.Errorf("uid %d: %+v", peer.UID, resp)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("handler ran %d times, want 1", calls.Load())
	}
	resp = roundTrip(t, s, `{"id":"c9","cmd":"status","x":1}`+"\n", Peer{UID: allowedUID})
	if resp.Error == nil || resp.Error.Code != CodeBadRequest {
		t.Errorf("bad request: %+v", resp)
	}
	resp = roundTrip(t, s, `{"id":"c1","cmd":"status"}`, Peer{UID: allowedUID}) // EOF without newline
	if !resp.OK {
		t.Errorf("request without newline: %+v", resp.Error)
	}
	for name, req := range map[string]string{"empty": "", "oversized": `{"id":"c1","cmd":"status","args":"` + strings.Repeat("x", MaxRequestBytes) + `"}` + "\n"} {
		resp = roundTrip(t, s, req, Peer{UID: allowedUID})
		if resp.Error == nil || resp.Error.Code != CodeBadRequest {
			t.Errorf("%s: %+v", name, resp)
		}
	}
}

func TestHandlerErrors(t *testing.T) {
	tests := map[string]struct {
		h    Handler
		code string
	}{
		"protocol error": {func(context.Context, Command) (any, error) {
			return nil, Errorf(CodeHalted, "daemon is halted (circuit_breaker)")
		}, CodeHalted},
		"plain error": {func(context.Context, Command) (any, error) { return nil, errors.New("secret document text") }, CodeInternal},
		"panic":       {func(context.Context, Command) (any, error) { panic("boom") }, CodeInternal},
		"timeout":     {func(ctx context.Context, _ Command) (any, error) { <-ctx.Done(); return nil, ctx.Err() }, CodeTimeout},
		"bad result":  {func(context.Context, Command) (any, error) { return func() {}, nil }, CodeInternal},
	}
	for name, tc := range tests {
		s := testServer(tc.h)
		s.timeout = 50 * time.Millisecond
		resp := roundTrip(t, s, `{"id":"c1","cmd":"reload"}`+"\n", Peer{UID: allowedUID})
		if resp.OK || resp.Error == nil || resp.Error.Code != tc.code {
			t.Errorf("%s: %+v, want %s", name, resp.Error, tc.code)
		}
		if resp.Error != nil && strings.Contains(resp.Error.Message, "secret") {
			t.Errorf("%s: internal error message leaked: %q", name, resp.Error.Message)
		}
	}
}

// --- real socket (macOS: LOCAL_PEERCRED) ---

func requireDarwin(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("peer credentials need macOS (SPEC D7); run on the Mac")
	}
}

// socketPath returns a short path: sun_path is limited to 104 bytes on macOS.
func socketPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "tsc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "control.sock")
}

func startServer(t *testing.T, path string, allowed []int) *Server {
	t.Helper()
	s, err := Listen(path, allowed, echo)
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve()
	t.Cleanup(func() { s.Close() })
	return s
}

func TestSocketRoundTrip(t *testing.T) {
	requireDarwin(t)
	path := socketPath(t)
	startServer(t, path, []int{os.Getuid()})
	if fi, _ := os.Lstat(path); fi.Mode().Perm() != SocketMode {
		t.Errorf("socket mode %v, want %v", fi.Mode().Perm(), SocketMode)
	}
	ctx := context.Background()
	res, err := Call(ctx, path, "status", nil)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	json.Unmarshal(res, &got)
	if got["cmd"] != "status" || got["actor"] != "uid:"+itoa(os.Getuid()) {
		t.Errorf("result = %v (peer uid from LOCAL_PEERCRED)", got)
	}
	_, err = Call(ctx, path, "undo", map[string]any{"target": "0"})
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodeBadRequest {
		t.Errorf("invalid args: %v", err)
	}
}

func TestSocketForbidden(t *testing.T) {
	requireDarwin(t)
	path := socketPath(t)
	startServer(t, path, []int{os.Getuid() + 1})
	_, err := Call(context.Background(), path, "status", nil)
	var pe *Error
	if !errors.As(err, &pe) || pe.Code != CodeForbidden {
		t.Errorf("uid not allowed: %v, want forbidden", err)
	}
}

func TestListenSocketFile(t *testing.T) {
	requireDarwin(t)
	path := socketPath(t)

	// A stale socket (no daemon) is replaced.
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	s := startServer(t, path, []int{os.Getuid()})

	// A live socket is not taken over.
	if _, err := Listen(path, []int{os.Getuid()}, echo); !errors.Is(err, ErrInUse) {
		t.Errorf("live socket: %v, want ErrInUse", err)
	}
	s.Close()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Close left the socket file: %v", err)
	}
	if _, err := Call(context.Background(), path, "status", nil); !errors.Is(err, ErrUnreachable) {
		t.Errorf("no daemon: %v, want ErrUnreachable", err)
	}

	// Any other file at the path is never removed.
	os.WriteFile(path, []byte("keep"), 0o600)
	if _, err := Listen(path, []int{os.Getuid()}, echo); !errors.Is(err, ErrNotSocket) {
		t.Errorf("regular file: %v, want ErrNotSocket", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "keep" {
		t.Error("the file at the socket path was changed")
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestCloseTwice(t *testing.T) {
	requireDarwin(t)
	s, err := Listen(socketPath(t), []int{os.Getuid()}, echo)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error)
	go func() { done <- s.Serve() }()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if err := <-done; err != nil {
		t.Errorf("Serve after Close: %v", err)
	}
}
