// Package natstest is a NATS server small enough to read, for tests: it
// greets, checks credentials, keeps subscriptions and delivers what the
// test publishes. It speaks only as much of the protocol as evic uses.
package natstest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
)

// Config is how a Server behaves.
type Config struct {
	// User and Password, or Token, are what a client must send; all
	// empty admits anyone.
	User, Password, Token string
	// Refuse is sent as an -ERR in answer to every subscription.
	Refuse string
}

// Server is a fake NATS server on a local port.
type Server struct {
	Config
	ln    net.Listener
	mu    sync.Mutex
	conns map[net.Conn][]sub
}

type sub struct{ subject, sid string }

// Start listens on a free local port.
func Start(c Config) (*Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Server{Config: c, ln: ln, conns: map[net.Conn][]sub{}}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s, nil
}

// Addr is the server's host:port.
func (s *Server) Addr() string { return s.ln.Addr().String() }

// Close stops the server and drops every client.
func (s *Server) Close() {
	_ = s.ln.Close()
	s.Drop()
}

// Drop ends every connection, as a server going away does.
func (s *Server) Drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for conn := range s.conns {
		_ = conn.Close()
	}
}

// Subjects are the subjects subscribed to, sorted.
func (s *Server) Subjects() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, subs := range s.conns {
		for _, sub := range subs {
			out = append(out, sub.subject)
		}
	}
	sort.Strings(out)
	return out
}

// Publish delivers a message to every matching subscription, as HMSG
// when it has headers, and reports how many took it.
func (s *Server) Publish(subject string, headers map[string]string, body string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	sent := 0
	for conn, subs := range s.conns {
		for _, sub := range subs {
			if !Matches(sub.subject, subject) {
				continue
			}
			if len(headers) == 0 {
				fmt.Fprintf(conn, "MSG %s %s %d\r\n%s\r\n", subject, sub.sid, len(body), body)
			} else {
				head := "NATS/1.0\r\n"
				names := make([]string, 0, len(headers))
				for name := range headers {
					names = append(names, name)
				}
				sort.Strings(names)
				for _, name := range names {
					head += name + ": " + headers[name] + "\r\n"
				}
				head += "\r\n"
				fmt.Fprintf(conn, "HMSG %s %s %d %d\r\n%s%s\r\n", subject, sub.sid, len(head), len(head)+len(body), head, body)
			}
			sent++
		}
	}
	return sent
}

// Matches reports whether a subscription's subject covers a published
// one: * stands for one token and > for one or more.
func Matches(pattern, subject string) bool {
	p, s := strings.Split(pattern, "."), strings.Split(subject, ".")
	for i, token := range p {
		if token == ">" {
			return len(s) > i
		}
		if i >= len(s) || (token != "*" && token != s[i]) {
			return false
		}
	}
	return len(p) == len(s)
}

func (s *Server) serve(conn net.Conn) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		_ = conn.Close()
	}()
	s.mu.Lock()
	s.conns[conn] = nil
	auth := s.User != "" || s.Token != ""
	s.mu.Unlock()
	fmt.Fprintf(conn, "INFO {\"server_id\":\"natstest\",\"headers\":true,\"max_payload\":1048576,\"auth_required\":%t}\r\n", auth)
	in := bufio.NewScanner(conn)
	for in.Scan() {
		op, rest, _ := strings.Cut(in.Text(), " ")
		switch strings.ToUpper(op) {
		case "CONNECT":
			var c struct {
				User  string `json:"user"`
				Pass  string `json:"pass"`
				Token string `json:"auth_token"`
			}
			_ = json.Unmarshal([]byte(rest), &c)
			if c.User != s.User || c.Pass != s.Password || c.Token != s.Token {
				fmt.Fprint(conn, "-ERR 'Authorization Violation'\r\n")
				return
			}
		case "SUB":
			if s.Refuse != "" {
				fmt.Fprintf(conn, "-ERR '%s'\r\n", s.Refuse)
				continue
			}
			f := strings.Fields(rest)
			if len(f) < 2 {
				return
			}
			s.mu.Lock()
			s.conns[conn] = append(s.conns[conn], sub{f[0], f[len(f)-1]})
			s.mu.Unlock()
		case "PING":
			s.mu.Lock() // not in the middle of a Publish
			fmt.Fprint(conn, "PONG\r\n")
			s.mu.Unlock()
		}
	}
}
