package pcapp

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"io"
	"net"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

// testSSHServer is a minimal sshd: public-key auth for one key, user tidysafe-tunnel, and
// direct-tcpip forwarded to uiAddr (whatever address the client asks for). It records every
// channel type the client opens, so tests can check that no session is ever requested (I15).
type testSSHServer struct {
	t        *testing.T
	ln       net.Listener
	hostKey  ssh.Signer
	allowed  ssh.PublicKey
	uiAddr   string // where direct-tcpip goes; "" refuses (daemon down)
	mu       sync.Mutex
	channels []string
	requests []string
	users    []string
	conns    []net.Conn
}

func newTestSSHServer(t *testing.T, client ed25519.PrivateKey, uiAddr string) *testSSHServer {
	t.Helper()
	_, hk, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(hk)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ssh.NewPublicKey(client.Public())
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &testSSHServer{t: t, ln: ln, hostKey: signer, allowed: pub, uiAddr: uiAddr}
	t.Cleanup(s.close)
	go s.serve()
	return s
}

func (s *testSSHServer) close() {
	s.ln.Close()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.Close()
	}
}

// dropAll ends every connection, as a Mac that goes away would.
func (s *testSSHServer) dropAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.Close()
	}
	s.conns = nil
}

func (s *testSSHServer) seen() (channels, requests, users []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.channels...), append([]string(nil), s.requests...), append([]string(nil), s.users...)
}

func (s *testSSHServer) serve() {
	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(md ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			s.mu.Lock()
			s.users = append(s.users, md.User())
			s.mu.Unlock()
			if md.User() == TunnelUser && string(k.Marshal()) == string(s.allowed.Marshal()) {
				return nil, nil
			}
			return nil, io.EOF
		},
	}
	cfg.AddHostKey(s.hostKey)
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.conns = append(s.conns, c)
		s.mu.Unlock()
		go s.handle(c, cfg)
	}
}

func (s *testSSHServer) handle(c net.Conn, cfg *ssh.ServerConfig) {
	sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		c.Close()
		return
	}
	defer sc.Close()
	go func() {
		for r := range reqs {
			s.mu.Lock()
			s.requests = append(s.requests, r.Type)
			s.mu.Unlock()
			r.Reply(false, nil) // as OpenSSH answers keepalive@openssh.com
		}
	}()
	for nc := range chans {
		s.mu.Lock()
		s.channels = append(s.channels, nc.ChannelType())
		s.mu.Unlock()
		if nc.ChannelType() != "direct-tcpip" || s.uiAddr == "" {
			nc.Reject(ssh.ConnectionFailed, "connect failed")
			continue
		}
		extra := nc.ExtraData()
		if len(extra) < 4 {
			nc.Reject(ssh.ConnectionFailed, "bad request")
			continue
		}
		hostLen := binary.BigEndian.Uint32(extra)
		if want := "127.0.0.1"; int(hostLen) != len(want) || string(extra[4:4+hostLen]) != want {
			nc.Reject(ssh.Prohibited, "not permitted")
			continue
		}
		up, err := net.Dial("tcp", s.uiAddr)
		if err != nil {
			nc.Reject(ssh.ConnectionFailed, "connect failed")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			up.Close()
			continue
		}
		go ssh.DiscardRequests(creqs)
		go func() {
			defer ch.Close()
			defer up.Close()
			go func() { io.Copy(up, ch); up.Close() }()
			io.Copy(ch, up)
		}()
	}
}

func (s *testSSHServer) hostPub() ssh.PublicKey { return s.hostKey.PublicKey() }
