package transport

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/yusufcanb/esp3"
)

func commonCommand(code byte) esp3.Packet {
	return esp3.Packet{Type: esp3.TypeCommonCommand, Data: []byte{code}}
}

// BaseID reads the controller's transmit base ID (CO_RD_IDBASE) and caches
// a successful result until CO_WR_IDBASE succeeds or the connection closes.
func (c *Conn) BaseID(ctx context.Context) (esp3.ID, error) {
	if err := c.acquire(ctx); err != nil {
		return 0, err
	}
	defer c.release()
	return c.readBaseID(ctx, ctx)
}

func (c *Conn) readBaseID(ctx, replyCtx context.Context) (esp3.ID, error) {
	if c.baseID != 0 {
		return c.baseID, nil
	}
	r, err := c.request(ctx, replyCtx, commonCommand(0x08))
	if err != nil {
		return 0, err
	}
	if len(r.Data) != 4 {
		return 0, fmt.Errorf("%w: base ID length %d", esp3.ErrInvalidData, len(r.Data))
	}
	id := esp3.ID(binary.BigEndian.Uint32(r.Data))
	if id < 0xff800000 || id > 0xffffff80 {
		return 0, fmt.Errorf("%w: invalid base ID %s", esp3.ErrInvalidData, id)
	}
	c.baseID = id
	return id, nil
}

// Version contains the CO_RD_VERSION fields in wire order. The application
// and API version bytes are main, beta, alpha and build.
type Version struct {
	Application, API [4]byte
	ChipID           esp3.ID
	Device           [4]byte
	Description      string
}

// Version reads software, radio and device information from this controller.
func (c *Conn) Version(ctx context.Context) (Version, error) {
	r, err := c.Request(ctx, commonCommand(0x03))
	if err != nil {
		return Version{}, err
	}
	if len(r.Data) != 32 {
		return Version{}, fmt.Errorf("%w: version length %d", esp3.ErrInvalidData, len(r.Data))
	}
	desc, _, _ := bytes.Cut(r.Data[16:32], []byte{0})
	return Version{
		Application: [4]byte(r.Data[0:4]), API: [4]byte(r.Data[4:8]),
		ChipID: esp3.ID(binary.BigEndian.Uint32(r.Data[8:12])), Device: [4]byte(r.Data[12:16]),
		Description: string(desc),
	}, nil
}

type teachQuery struct {
	radio   esp3.Radio
	expires time.Time
}

// EEP §3.2.5 gives the responder 500 ms from query reception. The longer
// receive timeout on the querying device includes radio transmission time.
const teachInSendWindow = 500 * time.Millisecond

func pendingTeachIn(p esp3.Packet) teachQuery {
	r, err := p.Radio()
	if err != nil || r.RORG != esp3.RORGUTE {
		return teachQuery{}
	}
	u, err := r.UTE()
	if err != nil || u.IsResponse || !u.ResponseExpected || u.Request == esp3.UTEDelete {
		return teachQuery{}
	}
	// The application owns the original data as soon as Receive returns.
	r.Payload = bytes.Clone(r.Payload)
	return teachQuery{radio: r, expires: time.Now().Add(teachInSendWindow)}
}

// Keep the reader free to receive the base ID and transmit acknowledgement.
func (c *Conn) teachLoop() {
	defer c.workers.Done()
	for {
		select {
		case <-c.done:
			return
		case query := <-c.teach:
			err := c.answer(query)
			if err != nil {
				select {
				case <-c.done:
					if errors.Is(err, c.cause) {
						return
					}
				default:
				}
				if !c.enqueue(incoming{err: fmt.Errorf("esp3: teach-in for %s: %w", query.radio.Sender, err)}) {
					return
				}
			}
		}
	}
}

func (c *Conn) answer(q teachQuery) error {
	ctx, cancel := context.WithDeadline(context.Background(), q.expires)
	defer cancel()
	if err := c.acquire(ctx); err != nil {
		return err
	}
	defer c.release()
	// Limit deferred controller replies separately from the UTE send window.
	ack, stop := context.WithDeadline(context.Background(), q.expires.Add(time.Second))
	defer stop()
	id, err := c.readBaseID(ctx, ack)
	if err != nil {
		return err
	}
	r := q.radio
	if r.Sender == id || (r.Destination != esp3.Broadcast && r.Destination != id) {
		return nil
	}
	reply, err := r.UTEResponse(id, esp3.UTETeachInAccepted)
	if err != nil {
		return err
	}
	if !time.Now().Before(q.expires) {
		return context.DeadlineExceeded
	}
	_, err = c.request(ctx, ack, reply)
	return err
}
