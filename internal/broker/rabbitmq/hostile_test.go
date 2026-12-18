package rabbitmq

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// method is one method frame on channel 0.
func tuneFrame(class, number uint16, args ...[]byte) []byte {
	payload := binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(nil, class), number)
	for _, a := range args {
		payload = append(payload, a...)
	}
	out := []byte{1, 0, 0}
	out = binary.BigEndian.AppendUint32(out, uint32(len(payload))) //nolint:gosec // a test's frame
	return append(append(out, payload...), frameEnd)
}

func longString(s string) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(s))), s...) //nolint:gosec // a test's string
}

// A broker that proposes the largest frame there is, then sends a
// header claiming one: evic agrees its own size and refuses the frame.
func TestABrokersFrameSizeIsNotBelieved(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	agreed := make(chan uint32, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		br := bufio.NewReader(conn)
		_, _ = br.Discard(8) // the protocol header
		_, _ = conn.Write(tuneFrame(10, 10, []byte{0, 9}, longString(""), longString("PLAIN"), longString("en_US")))
		if _, err := readFrame(br, firstFrames); err != nil { // start-ok
			return
		}
		tune := binary.BigEndian.AppendUint16(nil, 2047)
		tune = binary.BigEndian.AppendUint32(tune, 0xFFFFFFFF)
		tune = binary.BigEndian.AppendUint16(tune, 0)
		_, _ = conn.Write(tuneFrame(10, 30, tune))
		ok, err := readFrame(br, firstFrames)
		if err != nil || len(ok.payload) < 10 {
			return
		}
		agreed <- binary.BigEndian.Uint32(ok.payload[6:])
		_, _ = conn.Write([]byte{1, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF})
		// Closing with evic's next frame unread resets the connection on
		// Windows before evic has read the header, so read until it hangs up.
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		_, _ = io.Copy(io.Discard, br)
	}()
	a, err := New(Options{URL: ln.Addr().String(), Exchanges: []string{"x"}, Env: func(string) string { return "" }})
	if err != nil {
		t.Fatal(err)
	}
	err = a.Open(context.Background())
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("Open: %v", err)
	}
	if got := <-agreed; got != defaultFrames {
		t.Errorf("evic agreed frames of %d bytes, want %d", got, defaultFrames)
	}
}

func FuzzReadFrame(f *testing.F) {
	f.Add(tuneFrame(10, 30, []byte{0, 0, 0, 2, 0, 0, 0, 0}))
	f.Add([]byte{1, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF})
	f.Fuzz(func(t *testing.T, raw []byte) {
		br := bufio.NewReader(bytes.NewReader(raw))
		for {
			got, err := readFrame(br, defaultFrames)
			if err != nil {
				return
			}
			if len(got.payload) > defaultFrames {
				t.Fatalf("a frame of %d bytes", len(got.payload))
			}
		}
	})
}

func TestCaution(t *testing.T) {
	none := func(string) string { return "" }
	for url, want := range map[string]bool{
		"amqp://evic:secret@rabbit.example.com":  true,
		"amqps://evic:secret@rabbit.example.com": false,
		"amqp://evic:secret@127.0.0.1":           false,
		"amqp://rabbit.example.com":              false, // guest, which is no secret
	} {
		a, err := New(Options{URL: url, Exchanges: []string{"x"}, Env: none})
		if err != nil {
			t.Fatal(err)
		}
		if got := a.Caution() != ""; got != want {
			t.Errorf("%s: caution %q", url, a.Caution())
		}
	}
}
