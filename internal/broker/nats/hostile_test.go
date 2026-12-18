package nats

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"testing"
	"time"
)

// A server that claims an absurd max_payload, then a message of that
// size: the message is refused, and evic is still standing.
func TestAServersMaxPayloadIsNotBelieved(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		fmt.Fprint(conn, "INFO {\"max_payload\":4611686018427387903}\r\n")
		in := bufio.NewScanner(conn)
		for in.Scan() {
			if in.Text() == "PING" {
				fmt.Fprint(conn, "PONG\r\nMSG payments.made 1 9223372036854775800\r\n")
			}
		}
	}()
	a, err := New(Options{URL: ln.Addr().String(), Subjects: []string{"payments.>"}, Env: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Open(context.Background()); err != nil {
		return // refused while opening: as good
	}
	defer func() { _ = a.Close(context.Background()) }()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := a.Receive(ctx); err == nil || ctx.Err() != nil {
		t.Errorf("Receive: %v", err)
	}
}

func FuzzReadMessage(f *testing.F) {
	f.Add("payments.made 1 5", []byte("hello\r\n"), false)
	f.Add("payments.made 1 12 17", []byte("NATS/1.0\r\n\r\nhello\r\n"), true)
	f.Add("a 1 9223372036854775800", []byte{}, false)
	f.Fuzz(func(t *testing.T, args string, body []byte, headers bool) {
		m, err := readMessage(bufio.NewReader(bytes.NewReader(body)), headers, args, 1<<20)
		if err == nil && len(m.Body) > len(body) {
			t.Errorf("a body of %d bytes from %d", len(m.Body), len(body))
		}
	})
}

func TestCaution(t *testing.T) {
	none := func(string) string { return "" }
	for url, want := range map[string]bool{
		"nats://evic:secret@nats.example.com": true,
		"nats://token@nats.example.com":       true,
		"tls://evic:secret@nats.example.com":  false,
		"nats://evic:secret@localhost":        false,
		"nats://nats.example.com":             false,
	} {
		a, err := New(Options{URL: url, Env: none})
		if err != nil {
			t.Fatal(err)
		}
		if got := a.Caution() != ""; got != want {
			t.Errorf("%s: caution %q", url, a.Caution())
		}
	}
}
