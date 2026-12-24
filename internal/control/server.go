package control

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"sync"
	"time"
)

// Timeouts (§5.2: the caller waits up to 60 s for the worker; the command still completes).
const (
	HandlerTimeout = 60 * time.Second
	readTimeout    = 10 * time.Second
	writeTimeout   = 10 * time.Second
)

// SocketMode lets members of group tidysafe (the admin user) connect; the directory is 0750
// tidysafe:tidysafe (§6.2) and the peer UID check is the actual authorization.
const SocketMode fs.FileMode = 0o660

var (
	// ErrInUse: another daemon answers on the socket.
	ErrInUse = errors.New("control: socket in use by a running daemon")
	// ErrNotSocket: the socket path exists and is not a socket; it is never removed.
	ErrNotSocket = errors.New("control: socket path exists and is not a socket")
)

// Handler executes a validated command. It returns the result (marshaled as JSON) or an error;
// a *Error is passed to the client as is, any other error becomes "internal".
type Handler func(ctx context.Context, c Command) (any, error)

// Server serves the control socket.
type Server struct {
	path    string
	ln      net.Listener
	allowed map[int]bool
	handle  Handler
	peerOf  func(net.Conn) (Peer, error)
	timeout time.Duration // handler timeout; HandlerTimeout except in tests
	wg      sync.WaitGroup
	mu      sync.Mutex // between a new connection and Close
	closed  chan struct{}
	once    sync.Once
	closeEr error
}

// Listen creates the socket at path. A stale socket file (no daemon answers) is replaced;
// a live one returns ErrInUse; any other file at path returns ErrNotSocket.
func Listen(path string, allowedUIDs []int, h Handler) (*Server, error) {
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&fs.ModeSocket == 0 {
			return nil, fmt.Errorf("%w: %s", ErrNotSocket, path)
		}
		if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
			c.Close()
			return nil, fmt.Errorf("%w: %s", ErrInUse, path)
		}
		if err := os.Remove(path); err != nil {
			return nil, fmt.Errorf("control: remove stale socket: %w", err)
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, fmt.Errorf("control: %w", err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(true)
	if err := os.Chmod(path, SocketMode); err != nil {
		ln.Close()
		return nil, fmt.Errorf("control: %w", err)
	}
	allowed := make(map[int]bool, len(allowedUIDs))
	for _, u := range allowedUIDs {
		allowed[u] = true
	}
	return &Server{path: path, ln: ln, allowed: allowed, handle: h, peerOf: peerCred, timeout: HandlerTimeout, closed: make(chan struct{})}, nil
}

// Serve accepts connections until Close. Each connection carries one request.
func (s *Server) Serve() error {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.closed:
				return nil
			default:
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return fmt.Errorf("control: accept: %w", err)
		}
		if !s.begin() { // accepted while Close was called
			conn.Close()
			return nil
		}
		go func() {
			defer s.wg.Done()
			defer conn.Close()
			peer, err := s.peerOf(conn)
			if err != nil {
				peer = Peer{UID: -1}
			}
			s.serveConn(conn, peer)
		}()
	}
}

// begin counts a new request, unless the server is closed: Close must not miss one.
func (s *Server) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	select {
	case <-s.closed:
		return false
	default:
		s.wg.Add(1)
		return true
	}
}

// Close stops accepting, waits for running requests and removes the socket file. It may be
// called more than once (shutdown paths can overlap).
func (s *Server) Close() error {
	s.once.Do(func() {
		s.mu.Lock()
		close(s.closed)
		s.mu.Unlock()
		s.closeEr = s.ln.Close()
		s.wg.Wait()
	})
	return s.closeEr
}

// deadliner is the part of net.Conn serveConn needs beyond io.ReadWriter.
type deadliner interface {
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

// serveConn reads one request, authorizes the peer, runs the handler and writes one response.
func (s *Server) serveConn(rw io.ReadWriter, peer Peer) {
	d, hasDeadline := rw.(deadliner)
	if hasDeadline {
		d.SetReadDeadline(time.Now().Add(readTimeout))
	}
	line, rerr := readLine(rw)
	var resp Response
	switch {
	case rerr != nil:
		resp.Error = rerr
	case !s.allowed[peer.UID]:
		// Checked before the request is interpreted: an unknown peer learns nothing.
		resp.Error = Errorf(CodeForbidden, "uid %d is not in control.allowed_uids", peer.UID)
	default:
		cmd, perr := decodeRequest(line)
		resp.ID = cmd.ID
		if perr != nil {
			resp.Error = perr
			break
		}
		cmd.Peer = peer
		resp = s.run(cmd)
	}
	resp.OK = resp.Error == nil
	if hasDeadline {
		d.SetWriteDeadline(time.Now().Add(writeTimeout))
	}
	b, err := json.Marshal(resp)
	if err != nil {
		b, _ = json.Marshal(Response{ID: resp.ID, Error: Errorf(CodeInternal, "cannot encode result")})
	}
	rw.Write(append(b, '\n'))
}

func (s *Server) run(cmd Command) (resp Response) {
	resp.ID = cmd.ID
	ctx, cancel := context.WithTimeout(context.Background(), s.timeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			resp.Result, resp.Error = nil, Errorf(CodeInternal, "handler panic")
		}
	}()
	result, err := s.handle(ctx, cmd)
	if err != nil {
		var pe *Error
		switch {
		case errors.As(err, &pe):
			resp.Error = pe
		case errors.Is(err, context.DeadlineExceeded):
			resp.Error = Errorf(CodeTimeout, "the worker did not answer within %s; the command still completes", s.timeout)
		default:
			resp.Error = Errorf(CodeInternal, "%s failed", cmd.Name)
		}
		return resp
	}
	if result != nil {
		b, err := json.Marshal(result)
		if err != nil {
			resp.Error = Errorf(CodeInternal, "cannot encode result")
			return resp
		}
		resp.Result = b
	}
	return resp
}

// readLine reads one request line of at most MaxRequestBytes.
func readLine(r io.Reader) ([]byte, *Error) {
	br := bufio.NewReaderSize(io.LimitReader(r, MaxRequestBytes+1), 4096)
	var buf bytes.Buffer
	for {
		chunk, err := br.ReadSlice('\n')
		buf.Write(chunk)
		if buf.Len() > MaxRequestBytes {
			return nil, Errorf(CodeBadRequest, "request larger than %d bytes", MaxRequestBytes)
		}
		if err == nil {
			return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && buf.Len() > 0 {
			return buf.Bytes(), nil // client closed its write side without a newline
		}
		return nil, Errorf(CodeBadRequest, "no request received")
	}
}
