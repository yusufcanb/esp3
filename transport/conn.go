// Package transport connects an ESP3 host to a serial or TCP controller.
// Connections answer Universal Teach-In queries by default. Pass
// WithAutoTeachIn(false) to observe them without sending replies.
package transport

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"

	"github.com/yusufcanb/esp3"
)

// ErrQueueFull ends a connection when the consumer or controller falls
// behind. Already queued telemetry remains available through Receive.
var ErrQueueFull = errors.New("esp3: transport queue full")

type config struct{ autoTeachIn bool }

// Option configures a connection before it starts processing packets.
type Option func(*config)

// WithAutoTeachIn controls automatic acceptance of teach-in queries.
// It defaults to true. Delete requests always require an explicit decision.
func WithAutoTeachIn(enabled bool) Option {
	return func(cfg *config) { cfg.autoTeachIn = enabled }
}

type incoming struct {
	packet esp3.Packet
	err    error
}

// Conn owns one full-duplex ESP3 stream. Its methods may be used concurrently.
// Each stream needs its own Conn and must be closed when no longer needed.
type Conn struct {
	port            io.ReadWriteCloser
	done            chan struct{}
	stopOnce        sync.Once
	cause, closeErr error
	workers         sync.WaitGroup

	inbox chan incoming
	teach chan teachQuery

	// Replies have no request ID. Hold the gate across the entire exchange.
	gate    chan struct{}
	baseID  esp3.ID // protected by gate
	mu      sync.Mutex
	pending *exchange
}

// NewConn takes ownership of a stream, such as a net.Conn from Accept.
// The stream must have no outstanding commands or replies. Close on
// the stream must interrupt concurrent reads and writes.
func NewConn(port io.ReadWriteCloser, opts ...Option) *Conn {
	cfg := config{autoTeachIn: true}
	for _, opt := range opts {
		opt(&cfg)
	}
	c := &Conn{port: port, done: make(chan struct{}), inbox: make(chan incoming, 128), gate: make(chan struct{}, 1)}
	if cfg.autoTeachIn {
		c.teach = make(chan teachQuery, 16)
		c.workers.Add(1)
		go c.teachLoop()
	}
	c.workers.Add(1)
	go c.readLoop()
	return c
}

// OpenSerial opens an ESP3 controller at 57600 baud, 8 data bits, no parity
// and one stop bit.
func OpenSerial(path string, opts ...Option) (*Conn, error) {
	port, err := openPort(path)
	if err != nil {
		return nil, err
	}
	return NewConn(port, opts...), nil
}

// DialTCP opens a connection to a serial bridge at host:port. The context
// applies only to dialing. For an incoming TCP connection use NewConn.
func DialTCP(ctx context.Context, address string, opts ...Option) (*Conn, error) {
	var dialer net.Dialer
	port, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	return NewConn(port, opts...), nil
}

func (c *Conn) stop(cause error) {
	c.stopOnce.Do(func() {
		c.cause = cause
		close(c.done)
		c.closeErr = c.port.Close()
	})
}

// Close interrupts outstanding I/O and waits for the connection's workers.
// It is safe to call Close more than once.
func (c *Conn) Close() error {
	c.stop(net.ErrClosed)
	c.workers.Wait()
	return c.closeErr
}

// Receive returns the next unsolicited packet or recoverable frame error.
// Context cancellation stops this wait only. Buffered data may be read
// after disconnection, followed by the terminal error.
func (c *Conn) Receive(ctx context.Context) (esp3.Packet, error) {
	if err := ctx.Err(); err != nil {
		return esp3.Packet{}, err
	}
	select {
	case in := <-c.inbox:
		return in.packet, in.err
	case <-ctx.Done():
		return esp3.Packet{}, ctx.Err()
	case <-c.done:
		// A completed teach-in rejection can race the peer closing.
		// Both producers must finish before reporting the terminal error.
		c.workers.Wait()
		select {
		case in := <-c.inbox:
			return in.packet, in.err
		default:
			return esp3.Packet{}, c.cause
		}
	}
}

func (c *Conn) enqueue(in incoming) bool {
	select {
	case c.inbox <- in:
		return true
	default:
		// Blocking the reader here would also prevent command responses.
		c.stop(ErrQueueFull)
		return false
	}
}

func (c *Conn) readLoop() {
	defer c.workers.Done()
	d := esp3.NewDecoder(c.port)
	for {
		p, err := d.Decode()
		if err != nil {
			if errors.Is(err, esp3.ErrHeaderCRC) || errors.Is(err, esp3.ErrDataCRC) || errors.Is(err, esp3.ErrEmptyPacket) {
				if !c.enqueue(incoming{err: err}) {
					return
				}
				continue
			}
			c.stop(err)
			return
		}
		if c.routeReply(p) {
			continue
		}
		var query teachQuery
		if c.teach != nil && p.Type == esp3.TypeRadioERP1 {
			query = pendingTeachIn(p)
		}
		if !c.enqueue(incoming{packet: p}) {
			return
		}
		if query.radio.RORG == esp3.RORGUTE {
			select {
			case c.teach <- query:
			case <-c.done:
				return
			default:
				c.stop(ErrQueueFull)
				return
			}
		}
	}
}
