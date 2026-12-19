package transport_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yusufcanb/esp3"
	"github.com/yusufcanb/esp3/transport"
)

func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func pipe(t *testing.T, opts ...transport.Option) (*transport.Conn, net.Conn) {
	t.Helper()
	host, peer := net.Pipe()
	c := transport.NewConn(host, opts...)
	t.Cleanup(func() { peer.Close(); c.Close() })
	peer.SetDeadline(time.Now().Add(4 * time.Second))
	return c, peer
}

func wire(t *testing.T, p esp3.Packet) []byte {
	t.Helper()
	data, err := p.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func write(t *testing.T, w io.Writer, data []byte) {
	t.Helper()
	if n, err := w.Write(data); err != nil || n != len(data) {
		t.Fatalf("wrote %d of %d: %v", n, len(data), err)
	}
}

func expect(t *testing.T, r io.Reader, want []byte) {
	t.Helper()
	b := make([]byte, len(want))
	if _, err := io.ReadFull(r, b); err != nil || !bytes.Equal(b, want) {
		t.Fatalf("read %x want %x: %v", b, want, err)
	}
}

func fromHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func recv(t *testing.T, c *transport.Conn, ctx context.Context, want []byte) {
	t.Helper()
	got, err := c.Receive(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if b := wire(t, got); !bytes.Equal(b, want) {
		t.Fatalf("receive %x, want %x", b, want)
	}
}

func reply(data ...byte) esp3.Packet { return esp3.Packet{Type: esp3.TypeResponse, Data: data} }
func cmd(b byte) esp3.Packet         { return esp3.Packet{Type: esp3.TypeCommonCommand, Data: []byte{b}} }

func TestTCP(t *testing.T) {
	ctx := testContext(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	c, err := transport.DialTCP(ctx, listener.Addr().String(), transport.WithAutoTeachIn(false))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	peer, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	peer.SetDeadline(time.Now().Add(4 * time.Second))
	event := wire(t, esp3.Packet{Type: esp3.TypeEvent, Data: []byte{4, 5}})
	bad := bytes.Clone(event)
	bad[len(bad)-1] ^= 1
	write(t, peer, append([]byte{0, 7}, bad...))
	write(t, peer, event[:4])
	write(t, peer, event[4:])
	if _, err := c.Receive(ctx); !errors.Is(err, esp3.ErrDataCRC) {
		t.Fatal(err)
	}
	recv(t, c, ctx, event)
	write(t, peer, event[:6])
	peer.Close()
	if _, err := c.Receive(ctx); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}

func TestOpenErrors(t *testing.T) {
	if c, err := transport.OpenSerial(filepath.Join(t.TempDir(), "missing")); err == nil {
		c.Close()
		t.Fatal("opened missing device")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if c, err := transport.DialTCP(ctx, "127.0.0.1:1"); err == nil {
		c.Close()
		t.Fatal("ignored canceled dial")
	}
}

func TestBaseIDPreservesTraffic(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	query := fromHex(t, "5500010005700838")
	response := fromHex(t, "5500050102DB00FF9E55000A79")
	radio := fromHex(t, "55000A0701EBA5000055080181B7440001FFFFFFFF2D0075")
	event := wire(t, esp3.Packet{Type: esp3.TypeEvent, Data: []byte{4}})
	const callers = 16
	results := make(chan error, callers)
	for i := 0; i < callers; i++ {
		go func() {
			id, err := c.BaseID(ctx)
			if err == nil && id != 0xff9e5500 {
				err = fmt.Errorf("wrong base ID %s", id)
			}
			results <- err
		}()
	}
	expect(t, peer, query)
	write(t, peer, bytes.Join([][]byte{radio, event, response, event}, nil))
	for i := 0; i < callers; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	for _, b := range [][]byte{radio, event, event} {
		recv(t, c, ctx, b)
	}
}

func TestDeferredVersion(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	result := make(chan error, 1)
	go func() {
		v, err := c.Version(ctx)
		want := transport.Version{Application: [4]byte{1, 2, 3, 4}, API: [4]byte{5, 6, 7, 8}, ChipID: 0x11223344, Device: [4]byte{0, 1, 0, 2}, Description: "Test"}
		if err == nil && v != want {
			err = fmt.Errorf("version %+v, want %+v", v, want)
		}
		result <- err
	}()
	expect(t, peer, wire(t, cmd(3)))
	write(t, peer, wire(t, esp3.Packet{Type: esp3.TypeCommandAccepted, Data: []byte{0}}))
	// The controller can defer completion beyond the initial 500 ms window.
	select {
	case err := <-result:
		t.Fatalf("returned before RESPONSE: %v", err)
	case <-time.After(550 * time.Millisecond):
	}
	data := []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 0x11, 0x22, 0x33, 0x44, 0, 1, 0, 2}
	data = append(data, []byte("Test\x00unused bytes")[:16]...)
	write(t, peer, wire(t, reply(data...)))
	peer.Close()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
}

func TestRequestErrorsAndRetry(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	if err := c.Send(ctx, esp3.Packet{}); !errors.Is(err, esp3.ErrEmptyPacket) {
		t.Fatal(err)
	}
	sent := make(chan error, 1)
	go func() {
		r, err := c.Request(ctx, cmd(8))
		if r.Code != 2 || !bytes.Equal(r.Data, []byte{7}) {
			err = fmt.Errorf("response lost: %+v", r)
		}
		sent <- err
	}()
	expect(t, peer, wire(t, cmd(8)))
	write(t, peer, wire(t, reply(2, 7)))
	var controller *transport.ControllerError
	if err := <-sent; !errors.As(err, &controller) || controller.Code != esp3.ReturnNotSupported || controller.Error() == "" {
		t.Fatal(err)
	}

	for _, test := range []struct {
		name     string
		command  byte
		response esp3.Packet
	}{
		{"missing status", 8, esp3.Packet{Type: esp3.TypeResponse, Optional: []byte{1}}},
		{"short ID", 8, reply(0, 1)},
		{"invalid ID", 8, reply(0, 0xff, 0xff, 0xff, 0xff)},
		{"long ID", 8, reply(0, 0xff, 0x80, 0, 0, 1)},
		{"short version", 3, reply(0, 1)},
		{"long version", 3, reply(make([]byte, 34)...)},
	} {
		go func() {
			var err error
			if test.command == 3 {
				_, err = c.Version(ctx)
			} else {
				_, err = c.BaseID(ctx)
			}
			sent <- err
		}()
		expect(t, peer, wire(t, cmd(test.command)))
		write(t, peer, wire(t, test.response))
		if err := <-sent; !errors.Is(err, esp3.ErrInvalidData) {
			t.Fatalf("%s: %v", test.name, err)
		}
	}
	// A malformed ID must never poison the cache.
	go func() { _, err := c.BaseID(ctx); sent <- err }()
	expect(t, peer, wire(t, cmd(8)))
	write(t, peer, wire(t, reply(0, 0xff, 0x80, 0, 0)))
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
}

func TestBaseIDAfterWrite(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	sent := make(chan error, 1)
	checkID := func(want esp3.ID, response esp3.Packet) {
		t.Helper()
		go func() {
			id, err := c.BaseID(ctx)
			if err == nil && id != want {
				err = fmt.Errorf("base ID %s, want %s", id, want)
			}
			sent <- err
		}()
		expect(t, peer, wire(t, cmd(8)))
		write(t, peer, wire(t, response))
		if err := <-sent; err != nil {
			t.Fatal(err)
		}
	}
	checkID(0xff800000, reply(0, 0xff, 0x80, 0, 0))
	change := esp3.Packet{Type: esp3.TypeCommonCommand, Data: []byte{7, 0xff, 0x81, 0, 0}}
	go func() { sent <- c.Send(ctx, change) }()
	expect(t, peer, wire(t, change))
	write(t, peer, wire(t, reply(0)))
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	checkID(0xff810000, reply(0, 0xff, 0x81, 0, 0))
}

func TestConcurrentRequests(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	const n = 32
	results := make(chan error, n)
	for i := 1; i <= n; i++ {
		go func(code byte) {
			r, err := c.Request(ctx, cmd(code))
			if err == nil && !bytes.Equal(r.Data, []byte{code}) {
				err = fmt.Errorf("mixed replies: %d got %x", code, r.Data)
			}
			results <- err
		}(byte(i))
	}
	d := esp3.NewDecoder(peer)
	for i := 0; i < n; i++ {
		p, err := d.Decode()
		if err != nil || len(p.Data) != 1 {
			t.Fatalf("decode: %+v %v", p, err)
		}
		write(t, peer, wire(t, reply(0, p.Data[0])))
	}
	for i := 0; i < n; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
}

func TestQueuedCancellationAndClose(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	sent := make(chan error, 1)
	go func() { sent <- c.Send(ctx, cmd(8)) }()
	expect(t, peer, wire(t, cmd(8)))
	expired, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.Receive(expired); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := c.Send(expired, cmd(3)); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	write(t, peer, wire(t, reply(0)))
	if err := <-sent; err != nil {
		t.Fatal(err)
	}

	go func() { _, err := c.Receive(ctx); sent <- err }()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := c.Close(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if err := <-sent; !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
	if _, err := c.BaseID(ctx); !errors.Is(err, net.ErrClosed) {
		t.Fatal(err)
	}
}

func TestActiveCancel(t *testing.T) {
	for _, n := range []int{1, 8} {
		t.Run(fmt.Sprintf("read-%d", n), func(t *testing.T) {
			c, peer := pipe(t)
			ctx, cancel := context.WithCancel(testContext(t))
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- c.Send(ctx, cmd(8)) }()
			expect(t, peer, wire(t, cmd(8))[:n])
			cancel()
			select {
			case err := <-result:
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("cancellation stalled")
			}
			if err := c.Send(context.Background(), cmd(3)); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}

func TestResponseTimeout(t *testing.T) {
	ctx := testContext(t)
	c, peer := pipe(t)
	result := make(chan error, 1)
	go func() { result <- c.Send(ctx, cmd(3)) }()
	expect(t, peer, wire(t, cmd(3)))
	// An invalid flag or incomplete estimate must not defer the timeout.
	for _, p := range []esp3.Packet{
		{Type: esp3.TypeCommandAccepted, Data: []byte{0xff}},
		{Type: esp3.TypeCommandAccepted, Data: []byte{0, 9}},
		{Type: esp3.TypeCommandAccepted, Optional: []byte{1}},
	} {
		bad := wire(t, p)
		write(t, peer, bad)
		recv(t, c, ctx, bad)
	}
	if err := <-result; !errors.Is(err, transport.ErrResponseTimeout) {
		t.Fatal(err)
	}
	if _, err := c.Receive(ctx); !errors.Is(err, transport.ErrResponseTimeout) {
		t.Fatal(err)
	}
}
