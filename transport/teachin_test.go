package transport_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/yusufcanb/esp3"
	"github.com/yusufcanb/esp3/transport"
)

func ute(t *testing.T, control byte, destination esp3.ID) []byte {
	t.Helper()
	p, err := esp3.NewRadioPacket(esp3.RORGUTE, []byte{control, 0xff, 0x3e, 0, 1, 1, 0xd2}, 0x01020304, destination, 0)
	if err != nil {
		t.Fatal(err)
	}
	return wire(t, p)
}

func TestAutomaticTeachIn(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	query := ute(t, 0xa0, esp3.Broadcast)
	write(t, peer, query)
	expect(t, peer, wire(t, cmd(8)))
	received, err := c.Receive(ctx)
	if err != nil || !bytes.Equal(wire(t, received), query) {
		t.Fatalf("received query %+v: %v", received, err)
	}
	// Mutation by the consumer must not change the pending UTE reply.
	clear(received.Data)
	write(t, peer, wire(t, reply(0, 0xff, 0x80, 0, 0)))
	expected := esp3.Packet{Type: esp3.TypeRadioERP1, Data: fromHex(t, "D491FF3E000101D2FF80000000"), Optional: fromHex(t, "0301020304FF00")}
	expect(t, peer, wire(t, expected))
	write(t, peer, wire(t, reply(0)))

	// The next query uses the cached base ID and retains unidirectional mode.
	query = ute(t, 0, 0xff800000)
	write(t, peer, query)
	recv(t, c, ctx, query)
	expected.Data[1] = 0x11
	expect(t, peer, wire(t, expected))
	write(t, peer, wire(t, reply(4)))
	peer.Close()
	_, err = c.Receive(ctx)
	var status *transport.ControllerError
	if !errors.As(err, &status) || status.Code != esp3.ReturnOperationDenied {
		t.Fatalf("automatic reply error: %v", err)
	}
	if _, err := c.Receive(ctx); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
}

func TestExpiredTeachIn(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	sent := make(chan error, 1)
	go func() { _, err := c.BaseID(ctx); sent <- err }()
	expect(t, peer, wire(t, cmd(8)))
	write(t, peer, wire(t, reply(0, 0xff, 0x80, 0, 0)))
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	go func() { sent <- c.Send(ctx, cmd(3)) }()
	expect(t, peer, wire(t, cmd(3)))
	write(t, peer, wire(t, esp3.Packet{Type: esp3.TypeCommandAccepted, Data: []byte{1}}))

	// Both requests age while the command owns the connection, including
	// the second one waiting in the teach-in queue.
	query := ute(t, 0x80, esp3.Broadcast)
	write(t, peer, bytes.Repeat(query, 2))
	for range 2 {
		recv(t, c, ctx, query)
	}
	// Release the gate after the 500 ms send deadline, but before the
	// querying device's 700 ms receive deadline.
	time.Sleep(600 * time.Millisecond)
	write(t, peer, wire(t, reply(0)))
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	// A fresh command still works, with no late radio replies.
	go func() { sent <- c.Send(ctx, cmd(2)) }()
	expect(t, peer, wire(t, cmd(2)))
	write(t, peer, wire(t, reply(0)))
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := c.Receive(ctx); !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			t.Fatalf("expected expired teach-in, got %v", err)
		}
	}
}

func TestDeferredTeachInAcknowledgement(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	query := ute(t, 0x80, esp3.Broadcast)
	write(t, peer, query)
	recv(t, c, ctx, query)
	expect(t, peer, wire(t, cmd(8)))
	write(t, peer, wire(t, reply(0, 0xff, 0x80, 0, 0)))
	expected := esp3.Packet{Type: esp3.TypeRadioERP1, Data: fromHex(t, "D491FF3E000101D2FF80000000"), Optional: fromHex(t, "0301020304FF00")}
	expect(t, peer, wire(t, expected))
	// The radio response went out on time. The controller can still defer
	// its own acknowledgement beyond the teach-in transmission window.
	write(t, peer, wire(t, esp3.Packet{Type: esp3.TypeCommandAccepted, Data: []byte{1, 4, 176}}))
	time.Sleep(1100 * time.Millisecond)
	write(t, peer, wire(t, reply(4)))
	var status *transport.ControllerError
	if _, err := c.Receive(ctx); !errors.As(err, &status) || status.Code != esp3.ReturnOperationDenied {
		t.Fatal(err)
	}
}

func TestTeachInFilters(t *testing.T) {
	for _, test := range []struct {
		name     string
		opts     []transport.Option
		controls []byte
	}{
		{"disabled", []transport.Option{transport.WithAutoTeachIn(false)}, []byte{0xa0, 0x80}},
		{"reply delete suppressed and invalid", nil, []byte{0x91, 0x90, 0xc0, 0xb0}},
	} {
		t.Run(test.name, func(t *testing.T) {
			c, peer := pipe(t, test.opts...)
			ctx := testContext(t)
			for _, ctl := range test.controls {
				in := ute(t, ctl, esp3.Broadcast)
				write(t, peer, in)
				recv(t, c, ctx, in)
			}
			peer.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
			var b [1]byte
			n, err := peer.Read(b[:])
			var timeout net.Error
			if n != 0 || !errors.As(err, &timeout) || !timeout.Timeout() {
				t.Fatalf("unexpected automatic traffic %x: %v", b, err)
			}
		})
	}
}

func TestForeignTeachIn(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	foreign := ute(t, 0xa0, 0xff910000)
	write(t, peer, foreign)
	expect(t, peer, wire(t, cmd(8)))
	write(t, peer, wire(t, reply(0, 0xff, 0x80, 0, 0)))
	recv(t, c, ctx, foreign)
	self, err := esp3.NewRadioPacket(esp3.RORGUTE, []byte{0x80, 0xff, 0x3e, 0, 1, 1, 0xd2}, 0xff800000, esp3.Broadcast, 0)
	if err != nil {
		t.Fatal(err)
	}
	write(t, peer, wire(t, self))
	recv(t, c, ctx, wire(t, self))
	// The worker processes in order. Only the last query may get a reply.
	local := ute(t, 0, esp3.Broadcast)
	write(t, peer, local)
	recv(t, c, ctx, local)
	expected := esp3.Packet{Type: esp3.TypeRadioERP1, Data: fromHex(t, "D411FF3E000101D2FF80000000"), Optional: fromHex(t, "0301020304FF00")}
	expect(t, peer, wire(t, expected))
	write(t, peer, wire(t, reply(0)))
}

func TestTeachInDuringCommand(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	result := make(chan error, 1)
	go func() { result <- c.Send(ctx, cmd(2)) }()
	expect(t, peer, wire(t, cmd(2)))
	query := ute(t, 0x80, esp3.Broadcast)
	write(t, peer, query)
	recv(t, c, ctx, query)
	write(t, peer, wire(t, reply(0)))
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	expect(t, peer, wire(t, cmd(8)))
	write(t, peer, wire(t, reply(2)))
	var status *transport.ControllerError
	if _, err := c.Receive(ctx); !errors.As(err, &status) || status.Code != esp3.ReturnNotSupported {
		t.Fatal(err)
	}
}
