package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/yusufcanb/esp3"
)

// ErrResponseTimeout means the controller sent neither RESPONSE nor
// COMMAND_ACCEPTED within the initial ESP3 response window.
var ErrResponseTimeout = errors.New("esp3: controller response timeout")

// ControllerError is a nonzero return code from the controller.
type ControllerError struct{ Code esp3.ReturnCode }

func (e *ControllerError) Error() string {
	return fmt.Sprintf("esp3: controller returned 0x%02X", e.Code)
}

type exchange struct {
	accepted chan struct{}
	reply    chan esp3.Packet
}

// routeReply runs on the only reader. A deferred command still owns the
// next RESPONSE, even while radio telegrams and events continue arriving.
func (c *Conn) routeReply(p esp3.Packet) bool {
	if p.Type != esp3.TypeResponse && p.Type != esp3.TypeCommandAccepted {
		return false
	}
	// ESP3 table 130 gives a one-byte flag and also describes a two-byte
	// estimate. Accept the flag alone or the complete extended form.
	if p.Type == esp3.TypeCommandAccepted && ((len(p.Data) != 1 && len(p.Data) != 3) || p.Data[0] > 1) {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	x := c.pending
	if x == nil {
		return false
	}
	if p.Type == esp3.TypeCommandAccepted {
		select {
		case x.accepted <- struct{}{}:
		default:
		}
	} else {
		c.pending = nil
		x.reply <- p
	}
	return true
}

func (c *Conn) acquire(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return c.cause
	case c.gate <- struct{}{}:
	}
	if err := ctx.Err(); err != nil {
		c.release()
		return err
	}
	select {
	case <-c.done:
		c.release()
		return c.cause
	default:
		return nil
	}
}

func (c *Conn) release() { <-c.gate }

// Send writes a controller request, including an outbound ERP1 telegram,
// and waits for a successful controller reply. Use Request for reply data.
func (c *Conn) Send(ctx context.Context, p esp3.Packet) error {
	_, err := c.Request(ctx, p)
	return err
}

// Request serializes a host request with other commands and automatic
// teach-in replies. On a nonzero code it returns both the response and a
// *ControllerError. A canceled queued request has no effect on the stream.
// Cancellation during I/O closes the connection so a late reply cannot be
// attributed to another request. Use a context deadline for deferred commands.
func (c *Conn) Request(ctx context.Context, p esp3.Packet) (esp3.Response, error) {
	if err := c.acquire(ctx); err != nil {
		return esp3.Response{}, err
	}
	defer c.release()
	return c.request(ctx, ctx, p)
}

// Callers hold the gate. Automatic replies have an earlier write deadline
// than the deadline for receiving the controller's acknowledgement.
func (c *Conn) request(ctx, replyCtx context.Context, p esp3.Packet) (esp3.Response, error) {
	frame, err := p.MarshalBinary()
	if err != nil {
		return esp3.Response{}, err
	}
	if err := ctx.Err(); err != nil {
		return esp3.Response{}, err
	}
	x := &exchange{accepted: make(chan struct{}, 1), reply: make(chan esp3.Packet, 1)}
	// Closing the stream also interrupts a blocked Write on a full duplex pipe.
	stop := context.AfterFunc(ctx, func() { c.stop(ctx.Err()) })
	// Until the final checksum is submitted, a received RESPONSE cannot
	// possibly belong to this request. Keep those responses in the inbox.
	last := len(frame) - 1
	if err = writeFrame(c.port, frame[:last]); err == nil {
		c.mu.Lock()
		c.pending = x
		c.mu.Unlock()
		err = writeFrame(c.port, frame[last:])
	}
	if !stop() {
		c.stop(ctx.Err())
		return esp3.Response{}, ctx.Err()
	}
	if err != nil {
		c.stop(err)
		return esp3.Response{}, c.cause
	}

	packet, err := c.await(replyCtx, x)
	if err != nil {
		return esp3.Response{}, err
	}
	response, err := packet.Response()
	if err == nil && response.Code != esp3.ReturnOK {
		err = &ControllerError{Code: response.Code}
	}
	if err == nil && p.Type == esp3.TypeCommonCommand && len(p.Data) > 0 && p.Data[0] == 0x07 {
		c.baseID = 0 // CO_WR_IDBASE changed the controller's transmit address.
	}
	return response, err
}

func writeFrame(w io.Writer, frame []byte) error {
	for len(frame) > 0 {
		n, err := w.Write(frame)
		if err != nil {
			return err
		}
		if n <= 0 || n > len(frame) {
			return io.ErrShortWrite
		}
		frame = frame[n:]
	}
	return nil
}

func (c *Conn) await(ctx context.Context, x *exchange) (esp3.Packet, error) {
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	deadline := timer.C
	for {
		select {
		case p := <-x.reply:
			return p, nil
		case <-x.accepted:
			deadline = nil
		case <-ctx.Done():
			c.stop(ctx.Err())
			return esp3.Packet{}, ctx.Err()
		case <-c.done:
			// A peer may close immediately after its final complete reply.
			select {
			case p := <-x.reply:
				return p, nil
			default:
				return esp3.Packet{}, c.cause
			}
		case <-deadline:
			select {
			case p := <-x.reply:
				return p, nil
			case <-x.accepted:
				deadline = nil
			default:
				c.stop(ErrResponseTimeout)
				return esp3.Packet{}, ErrResponseTimeout
			}
		}
	}
}
