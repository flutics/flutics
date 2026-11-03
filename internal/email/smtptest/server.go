// Package smtptest provides a minimal SMTP server for tests.
package smtptest

import (
	"bufio"
	"crypto/tls"
	_ "embed"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
)

//go:embed testdata/cert.pem
var testCertPEM string

//go:embed testdata/key.pem
var testKeyPEM string

// Server is a line-oriented SMTP stub.
type Server struct {
	Addr        string
	TLSMode     string // starttls | plain
	RequireAuth bool
	User, Pass  string

	mu       sync.Mutex
	Messages [][]byte
	Rcpts    [][]string // envelope recipients per accepted message
	ln       net.Listener
	cert     tls.Certificate
}

// Start listens on 127.0.0.1:0.
func (s *Server) Start() error {
	cert, err := tls.X509KeyPair([]byte(testCertPEM), []byte(testKeyPEM))
	if err != nil {
		return err
	}
	s.cert = cert
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	s.Addr = ln.Addr().String()
	s.ln = ln
	go s.serve()
	return nil
}

// MessageCount returns captured DATA payloads.
func (s *Server) MessageCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.Messages)
}

func (s *Server) Close() error {
	if s.ln != nil {
		return s.ln.Close()
	}
	return nil
}

func (s *Server) serve() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(c)
	}
}

func (s *Server) handle(c net.Conn) {
	defer c.Close()
	br := bufio.NewReader(c)
	write := func(msg string) { _, _ = io.WriteString(c, msg) }
	write("220 smtptest\r\n")
	var data []byte
	var rcpts []string
	inData := false
	authed := !s.RequireAuth
	tlsActive := false
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		upper := strings.ToUpper(line)
		if inData {
			if line == "." {
				inData = false
				s.mu.Lock()
				s.Messages = append(s.Messages, data)
				s.Rcpts = append(s.Rcpts, rcpts)
				s.mu.Unlock()
				rcpts = nil
				write("250 ok\r\n")
				continue
			}
			data = append(data, []byte(line+"\n")...)
			continue
		}
		switch {
		case strings.HasPrefix(upper, "EHLO") || strings.HasPrefix(upper, "HELO"):
			write("250-localhost\r\n")
			if s.TLSMode == "starttls" && !tlsActive {
				write("250-STARTTLS\r\n")
			}
			write("250 AUTH PLAIN\r\n")
		case upper == "STARTTLS":
			if s.TLSMode != "starttls" || tlsActive {
				write("502 not available\r\n")
				continue
			}
			write("220 ready\r\n")
			tc := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{s.cert}})
			if err := tc.Handshake(); err != nil {
				return
			}
			c = tc
			br = bufio.NewReader(c)
			tlsActive = true
		case strings.HasPrefix(upper, "AUTH PLAIN"):
			if !s.RequireAuth {
				authed = true
				write("235 ok\r\n")
				continue
			}
			parts := strings.SplitN(line, " ", 2)
			if len(parts) != 2 {
				write("535 auth failed\r\n")
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(parts[1])
			if err != nil {
				write("535 auth failed\r\n")
				continue
			}
			fields := strings.Split(string(raw), "\x00")
			if len(fields) >= 3 && fields[1] == s.User && fields[2] == s.Pass {
				authed = true
				write("235 ok\r\n")
			} else {
				write("535 auth failed\r\n")
			}
		case strings.HasPrefix(upper, "MAIL FROM"):
			if !authed {
				write("530 auth required\r\n")
				continue
			}
			write("250 ok\r\n")
		case strings.HasPrefix(upper, "RCPT TO"):
			rcpts = append(rcpts, strings.Trim(strings.TrimSpace(line[len("RCPT TO:"):]), "<>"))
			write("250 ok\r\n")
		case upper == "DATA":
			if !authed {
				write("530 auth required\r\n")
				continue
			}
			if len(rcpts) == 0 { // like Postfix
				write("554 5.5.1 Error: no valid recipients\r\n")
				continue
			}
			data = nil
			inData = true
			write("354 go\r\n")
		case upper == "QUIT":
			write("221 bye\r\n")
			return
		default:
			write("502 unimplemented\r\n")
		}
	}
}

// HostPort splits Addr.
func HostPort(addr string) (string, int) {
	host, portStr, _ := net.SplitHostPort(addr)
	var port int
	fmt.Sscanf(portStr, "%d", &port)
	return host, port
}
