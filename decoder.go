package esp3

import (
	"bufio"
	"io"
)

// Decoder reads successive ESP3 frames from a stream. Use one decoder per
// stream because it may buffer bytes beyond the current packet.
type Decoder struct {
	r    *bufio.Reader
	h    header
	body []byte // Non-nil while a validated frame is in progress.
}

// NewDecoder returns a decoder for r.
func NewDecoder(r io.Reader) *Decoder {
	return &Decoder{r: bufio.NewReader(r)}
}

// Decode returns one packet, skipping noise before the sync byte. The packet
// owns its data and remains valid after the next call. Call Decode again after
// ErrHeaderCRC, ErrEmptyPacket or ErrDataCRC to resume scanning. Retrying
// after a temporary reader error resumes the partial frame. An exhausted
// stream returns io.EOF, and a truncated frame returns io.ErrUnexpectedEOF.
func (d *Decoder) Decode() (Packet, error) {
	if d.body == nil {
		h, err := d.nextHeader()
		if err != nil {
			return Packet{}, err
		}
		d.h = h
		d.body = make([]byte, 0, h.bodyLen)
	}
	// ReadByte buffers reads and bounds retries on readers returning (0, nil).
	// Keep the bytes already read if the underlying stream times out.
	for len(d.body) < d.h.bodyLen {
		b, err := d.r.ReadByte()
		if err != nil {
			return Packet{}, frameError(err)
		}
		d.body = append(d.body, b)
	}
	body := d.body
	d.body = nil
	p, err := d.h.packet(body)
	if err == ErrDataCRC && body[len(body)-1] == syncByte {
		// ESP3 §3.4.2: a missing CRC may put the next sync in its place.
		// The last reader operation was a successful ReadByte.
		d.r.UnreadByte()
	}
	return p, err
}

func (d *Decoder) nextHeader() (header, error) {
	for {
		first, err := d.r.Peek(1)
		if err != nil {
			return header{}, err
		}
		if first[0] != syncByte {
			d.r.Discard(1)
			continue
		}
		// Retain the sync and partial header across temporary reader errors.
		raw, err := d.r.Peek(1 + headerSize)
		if err != nil {
			return header{}, frameError(err)
		}
		h, err := parseHeader(raw[1:])
		if err != nil {
			d.r.Discard(headerRecoveryOffset(err))
			return header{}, err
		}
		d.r.Discard(1 + headerSize)
		return h, nil
	}
}

// EOF after a sync byte always means the frame was cut short.
func frameError(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
