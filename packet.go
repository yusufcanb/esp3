// Package esp3 reads and writes EnOcean Serial Protocol 3 frames.
// It preserves unknown packet types and leaves telegram interpretation to callers.
package esp3

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
)

// PacketType identifies the format of a packet's data and optional data.
type PacketType byte

const (
	TypeReserved         PacketType = 0x00
	TypeRadioERP1        PacketType = 0x01
	TypeResponse         PacketType = 0x02
	TypeRadioSubTel      PacketType = 0x03
	TypeEvent            PacketType = 0x04
	TypeCommonCommand    PacketType = 0x05
	TypeSmartAckCommand  PacketType = 0x06
	TypeRemoteManCommand PacketType = 0x07
	TypeRadioMessage     PacketType = 0x09
	TypeRadioERP2        PacketType = 0x0A
	TypeCommandAccepted  PacketType = 0x0C
	TypeRadio802154      PacketType = 0x10 // IEEE 802.15.4 radio
	TypeCommand24        PacketType = 0x11 // 2.4 GHz command
)

const (
	syncByte   = 0x55
	headerSize = 5 // Two length fields, packet type and header CRC, excluding sync.
	overhead   = 1 + headerSize + 1
)

var (
	// ErrHeaderCRC indicates that the frame lengths and type cannot be trusted.
	ErrHeaderCRC = errors.New("esp3: header CRC mismatch")
	// ErrDataCRC indicates a checksum failure over data and optional data.
	ErrDataCRC = errors.New("esp3: data CRC mismatch")
	// ErrEmptyPacket indicates that both payload lengths are zero.
	ErrEmptyPacket = errors.New("esp3: data and optional data are both empty")
	// ErrPacketTooLarge indicates that a length does not fit its wire field.
	ErrPacketTooLarge = errors.New("esp3: data exceeds 65535 bytes or optional data exceeds 255 bytes")
)

// Packet is an ESP3 frame without the sync byte, lengths or CRCs.
type Packet struct {
	Type     PacketType
	Data     []byte
	Optional []byte
}

// MarshalBinary builds a complete frame in a new buffer.
func (p Packet) MarshalBinary() ([]byte, error) {
	if len(p.Data) == 0 && len(p.Optional) == 0 {
		return nil, ErrEmptyPacket
	}
	if len(p.Data) > 0xffff || len(p.Optional) > 0xff {
		return nil, ErrPacketTooLarge
	}
	frame := make([]byte, overhead+len(p.Data)+len(p.Optional))
	frame[0] = syncByte
	binary.BigEndian.PutUint16(frame[1:3], uint16(len(p.Data)))
	frame[3] = byte(len(p.Optional))
	frame[4] = byte(p.Type)
	frame[5] = crc8(frame[1:5])
	body := frame[6 : len(frame)-1]
	copy(body, p.Data)
	copy(body[len(p.Data):], p.Optional)
	frame[len(frame)-1] = crc8(body)
	return frame, nil
}

// Parse skips noise and reads one frame. Packet fields and rest refer to buf.
// It returns io.EOF when there is no sync byte, or io.ErrUnexpectedEOF with
// the partial frame in rest if more bytes are needed. After ErrHeaderCRC or
// ErrEmptyPacket, rest starts at the next candidate sync. On ErrDataCRC a
// mismatching 0x55 is retained as a possible sync. Resume parsing rest.
func Parse(buf []byte) (packet Packet, rest []byte, err error) {
	buf = skipNoise(buf)
	if len(buf) == 0 {
		return Packet{}, nil, io.EOF
	}
	if len(buf) < 1+headerSize {
		return Packet{}, buf, io.ErrUnexpectedEOF
	}
	h, err := parseHeader(buf[1 : 1+headerSize])
	if err != nil {
		return Packet{}, skipNoise(buf[headerRecoveryOffset(err):]), err
	}
	body := buf[1+headerSize:]
	if len(body) < h.bodyLen {
		return Packet{}, buf, io.ErrUnexpectedEOF
	}
	packet, err = h.packet(body[:h.bodyLen])
	if err == ErrDataCRC && body[h.bodyLen-1] == syncByte {
		return Packet{}, body[h.bodyLen-1:], err
	}
	return packet, body[h.bodyLen:], err
}

// headerRecoveryOffset counts from the original sync. For an empty but
// CRC-valid header, skip the validated type and lengths. Only its CRC can
// double as the next sync (ESP3 §3.4.2). A bad CRC leaves all candidates open.
func headerRecoveryOffset(err error) int {
	if err == ErrEmptyPacket {
		return headerSize // sync + four header bytes, leaving the CRC
	}
	return 1
}

func skipNoise(buf []byte) []byte {
	if i := bytes.IndexByte(buf, syncByte); i >= 0 {
		return buf[i:]
	}
	return nil
}

type header struct {
	typ     PacketType
	dataLen int
	bodyLen int // Data, optional data and their shared CRC.
}

// parseHeader receives exactly headerSize bytes after sync. Never use a
// length for allocation or framing until its checksum has been verified.
func parseHeader(b []byte) (header, error) {
	if crc8(b[:4]) != b[4] {
		return header{}, ErrHeaderCRC
	}
	n := int(binary.BigEndian.Uint16(b[:2]))
	if n == 0 && b[2] == 0 {
		return header{}, ErrEmptyPacket
	}
	return header{typ: PacketType(b[3]), dataLen: n, bodyLen: n + int(b[2]) + 1}, nil
}

// packet receives exactly bodyLen bytes. Limit capacity so append cannot
// overwrite the adjacent field or the rest of the input stream.
func (h header) packet(body []byte) (Packet, error) {
	end := len(body) - 1
	if crc8(body[:end]) != body[end] {
		return Packet{}, ErrDataCRC
	}
	return Packet{
		Type:     h.typ,
		Data:     body[:h.dataLen:h.dataLen],
		Optional: body[h.dataLen:end:end],
	}, nil
}
