package esp3

import (
	"bufio"
	"io"
)

// Decoder reads successive ESP3 frames from a stream. Use one decoder per
// stream because it may buffer bytes beyond the current packet.
type Decoder struct {
	r *bufio.Reader
}

// NewDecoder returns a decoder for r.
func NewDecoder(r io.Reader) *Decoder {
	return &Decoder{r: bufio.NewReader(r)}
}

// Decode returns one packet, skipping noise before the sync byte. The packet
// owns its data and remains valid after the next call. Call Decode again after
// ErrHeaderCRC or ErrDataCRC to resume. An exhausted stream returns io.EOF,
// and a truncated frame returns io.ErrUnexpectedEOF.
func (d *Decoder) Decode() (Packet, error) {
	for {
		b, err := d.r.ReadByte()
		if err != nil {
			return Packet{}, err
		}
		if b == syncByte {
			break
		}
	}

	// Peek so a false sync cannot consume the start of a valid frame.
	raw, err := d.r.Peek(headerSize)
	if err != nil {
		return Packet{}, frameError(err)
	}
	h, err := parseHeader(raw)
	if err != nil {
		return Packet{}, err
	}
	d.r.Discard(headerSize) // All five bytes were buffered by Peek.

	body := make([]byte, h.bodyLen)
	if _, err := io.ReadFull(d.r, body); err != nil {
		return Packet{}, frameError(err)
	}
	return h.packet(body)
}

// EOF after a sync byte always means the frame was cut short, even when
// io.ReadFull did not receive any bytes from the body.
func frameError(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}
