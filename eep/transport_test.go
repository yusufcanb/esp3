package eep_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"github.com/yusufcanb/esp3/transport"
)

// Replay all profile fixtures while a controller request owns the stream.
// The peer fragments the frames, inserts a response and immediately closes.
func TestControllerProfileStream(t *testing.T) {
	cases := vectors[vector](t, "profiles")
	if len(cases) != 68 {
		t.Fatalf("want 68 profiles and layouts, got %d", len(cases))
	}
	var stream []byte
	for i, tc := range cases {
		if i == len(cases)/2 {
			// The base_id response from packets.json.
			stream = append(stream, 0x55, 0, 5, 0, 2, 0xce, 0, 0xff, 0x80, 0, 0, 0xda)
		}
		frame, err := hex.DecodeString(tc.Frame)
		if err != nil {
			t.Fatal(err)
		}
		stream = append(stream, frame...)
	}

	host, peer := net.Pipe()
	defer peer.Close()
	c := transport.NewConn(host)
	defer c.Close()
	deadline := time.Now().Add(5 * time.Second)
	if err := peer.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		id, err := c.BaseID(ctx)
		if err == nil && id != 0xff800000 {
			err = fmt.Errorf("wrong base ID %s", id)
		}
		done <- err
	}()
	want := []byte{0x55, 0, 1, 0, 5, 0x70, 8, 0x38}
	request := make([]byte, len(want))
	if _, err := io.ReadFull(peer, request); err != nil || !bytes.Equal(request, want) {
		t.Fatalf("base ID request %x: %v", request, err)
	}
	for len(stream) > 0 {
		n := min(13, len(stream))
		if _, err := peer.Write(stream[:n]); err != nil {
			t.Fatal(err)
		}
		stream = stream[n:]
	}
	peer.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	for i, tc := range cases {
		packet, err := c.Receive(ctx)
		if err != nil {
			t.Fatalf("packet %d: %v", i, err)
		}
		frame, err := packet.MarshalBinary()
		if err != nil || fmt.Sprintf("%X", frame) != tc.Frame {
			t.Fatalf("packet %d: got %x, want %s: %v", i, frame, tc.Frame, err)
		}
		r, err := packet.Radio()
		if err != nil {
			t.Fatal(err)
		}
		readings, err := profile(t, tc.EEP).DecodeWith(r, tc.Selector)
		if err != nil {
			t.Fatalf("%s: %v", tc.EEP, err)
		}
		checkReadings(t, readings, tc.Fields)
	}
	if _, err := c.Receive(ctx); err != io.EOF {
		t.Fatalf("expected end of stream, got %v", err)
	}
}
