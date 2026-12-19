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

type limitedWriter struct {
	net.Conn
	limit int
}

func (w limitedWriter) Write(data []byte) (int, error) {
	if w.limit == 0 {
		return 0, nil
	}
	return w.Conn.Write(data[:min(len(data), w.limit)])
}

func TestShortWrite(t *testing.T) {
	ctx := testContext(t)
	for _, limit := range []int{2, 0} {
		host, peer := net.Pipe()
		c := transport.NewConn(limitedWriter{Conn: host, limit: limit})
		t.Cleanup(func() { peer.Close(); c.Close() })
		peer.SetDeadline(time.Now().Add(2 * time.Second))
		sent := make(chan error, 1)
		go func() { sent <- c.Send(ctx, cmd(8)) }()
		if limit == 0 {
			if err := <-sent; !errors.Is(err, io.ErrShortWrite) {
				t.Fatal(err)
			}
			if _, err := c.Receive(ctx); !errors.Is(err, io.ErrShortWrite) {
				t.Fatal(err)
			}
		} else {
			expect(t, peer, wire(t, cmd(8)))
			write(t, peer, wire(t, reply(0)))
			if err := <-sent; err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestBoundedBacklog(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	event := wire(t, esp3.Packet{Type: esp3.TypeEvent, Data: []byte{4}})
	write(t, peer, bytes.Repeat(event, 129))
	// The reader must terminate, not block indefinitely behind telemetry.
	if _, err := peer.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	for i := 0; i < 128; i++ {
		recv(t, c, ctx, event)
	}
	if _, err := c.Receive(ctx); !errors.Is(err, transport.ErrQueueFull) {
		t.Fatal(err)
	}
}

func TestReceiveCancellation(t *testing.T) {
	c, peer := pipe(t)
	ctx, cancel := context.WithTimeout(testContext(t), 20*time.Millisecond)
	defer cancel()
	if _, err := c.Receive(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	notice := wire(t, reply(1))
	write(t, peer, notice)
	recv(t, c, testContext(t), notice)
}

func TestReadEndDuringRequest(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	sent := make(chan error, 1)
	go func() { _, err := c.Version(ctx); sent <- err }()
	expect(t, peer, wire(t, cmd(3)))
	peer.Close()
	if err := <-sent; !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
}

func TestEarlyResponse(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	sent := make(chan error, 1)
	go func() { sent <- c.Send(ctx, cmd(3)) }()
	frame := wire(t, cmd(3))
	expect(t, peer, frame[:1])
	// With the writer stalled partway through the frame, neither packet
	// can belong to this request.
	early := wire(t, reply(0))
	event := wire(t, esp3.Packet{Type: esp3.TypeEvent, Data: []byte{4}})
	write(t, peer, append(early, event...))
	recv(t, c, ctx, early)
	recv(t, c, ctx, event)
	expect(t, peer, frame[1:])
	write(t, peer, wire(t, reply(2)))
	var controller *transport.ControllerError
	if err := <-sent; !errors.As(err, &controller) || controller.Code != esp3.ReturnNotSupported {
		t.Fatal(err)
	}
}
