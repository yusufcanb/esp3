package esp3

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
)

// ID is a four-byte EnOcean device address in network byte order.
type ID uint32

// Broadcast addresses all receivers.
const Broadcast ID = 0xffffffff

// String writes four uppercase hex bytes, preserving leading zeros.
func (id ID) String() string {
	return fmt.Sprintf("%02X:%02X:%02X:%02X", byte(id>>24), byte(id>>16), byte(id>>8), byte(id))
}

// ParseID accepts either 01:23:AB:CD or 0123ABCD, in either case.
func ParseID(s string) (ID, error) {
	if len(s) == 11 && s[2] == ':' && s[5] == ':' && s[8] == ':' {
		s = s[:2] + s[3:5] + s[6:8] + s[9:]
	}
	var b [4]byte
	if len(s) != 8 {
		return 0, fmt.Errorf("esp3: invalid device ID %q", s)
	}
	if _, err := hex.Decode(b[:], []byte(s)); err != nil {
		return 0, fmt.Errorf("esp3: invalid device ID: %w", err)
	}
	return ID(binary.BigEndian.Uint32(b[:])), nil
}

// RORG identifies the radio telegram format inside an ERP1 packet.
type RORG byte

const (
	RORGRPS RORG = 0xF6
	RORG1BS RORG = 0xD5
	RORG4BS RORG = 0xA5
	RORGVLD RORG = 0xD2
	RORGUTE RORG = 0xD4
	RORGADT RORG = 0xA6 // Explicit addressed envelope. Payload starts with the inner RORG.
)

// Radio is an ERP1 telegram. Payload refers to the packet's data between
// the RORG and sender ID. The remaining fields are copied from the packet.
type Radio struct {
	RORG          RORG
	Payload       []byte
	Sender        ID
	Status        byte
	SubTelNum     byte // Zero when omitted.
	Destination   ID   // Broadcast when omitted.
	RSSI          byte // Unsigned magnitude in dBm, 0xFF for transmit or unknown.
	SecurityLevel byte // Zero when omitted.
}

// Radio interprets an ERP1 packet. Omitted trailing optional fields get
// defaults. Additional extension bytes remain available in Packet.Optional.
func (p Packet) Radio() (Radio, error) {
	if p.Type != TypeRadioERP1 {
		return Radio{}, ErrPacketType
	}
	// The shortest telegram has RORG, one payload byte, ID and status.
	if len(p.Data) < 7 {
		return Radio{}, fmt.Errorf("%w: short ERP1 telegram", ErrInvalidData)
	}
	n := len(p.Data) - 5
	r := Radio{
		RORG:        RORG(p.Data[0]),
		Payload:     p.Data[1:n:n],
		Sender:      ID(binary.BigEndian.Uint32(p.Data[n:])),
		Status:      p.Data[n+4],
		Destination: Broadcast,
		RSSI:        0xff,
	}
	opt := p.Optional
	if len(opt) > 1 && len(opt) < 5 {
		return Radio{}, fmt.Errorf("%w: partial destination ID", ErrInvalidData)
	}
	if len(opt) >= 1 {
		r.SubTelNum = opt[0]
	}
	if len(opt) >= 5 {
		r.Destination = ID(binary.BigEndian.Uint32(opt[1:5]))
	}
	if len(opt) >= 6 {
		r.RSSI = opt[5]
	}
	if len(opt) >= 7 {
		r.SecurityLevel = opt[6]
	}
	if err := checkRadio(r.RORG, r.Payload, r.Sender, r.Destination); err != nil {
		return Radio{}, err
	}
	return r, nil
}

// NewRadioPacket builds an outbound ERP1 frame using the standard transmit
// options. Use Broadcast for an undirected message. The payload is copied.
func NewRadioPacket(rorg RORG, payload []byte, sender, destination ID, status byte) (Packet, error) {
	if err := checkRadio(rorg, payload, sender, destination); err != nil {
		return Packet{}, err
	}
	data := make([]byte, len(payload)+6)
	data[0] = byte(rorg)
	copy(data[1:], payload)
	binary.BigEndian.PutUint32(data[1+len(payload):], uint32(sender))
	data[len(data)-1] = status
	opt := []byte{3, 0, 0, 0, 0, 0xff, 0}
	binary.BigEndian.PutUint32(opt[1:5], uint32(destination))
	return Packet{Type: TypeRadioERP1, Data: data, Optional: opt}, nil
}

func checkRadio(rorg RORG, payload []byte, sender, destination ID) error {
	if sender == Broadcast {
		return fmt.Errorf("%w: broadcast sender ID", ErrInvalidData)
	}
	if rorg == RORGADT {
		if destination == Broadcast {
			return fmt.Errorf("%w: ADT requires a destination ID", ErrInvalidData)
		}
		if len(payload) == 0 || RORG(payload[0]) == RORGADT {
			return fmt.Errorf("%w: missing or nested ADT format", ErrInvalidData)
		}
		// Check the inner telegram without changing the caller's payload.
		rorg, payload = RORG(payload[0]), payload[1:]
	}
	minLen, maxLen := 1, 14
	switch rorg {
	case RORGRPS, RORG1BS:
		maxLen = 1
	case RORG4BS:
		minLen, maxLen = 4, 4
	case RORGUTE:
		minLen, maxLen = 7, 7
	default:
		if destination != Broadcast {
			maxLen = 9
		}
	}
	if n := len(payload); n < minLen || n > maxLen {
		return fmt.Errorf("%w: RORG %02X has %d payload bytes", ErrInvalidData, rorg, n)
	}
	return nil
}

// DBm returns received signal strength and whether a measurement is present.
func (r Radio) DBm() (int, bool) {
	if r.RSSI == 0xff {
		return 0, false
	}
	return -int(r.RSSI), true
}

// RepeaterCount returns the hop count and false for reserved encodings.
// The do-not-repeat flag (0xF) denotes an original telegram with zero hops.
func (r Radio) RepeaterCount() (byte, bool) {
	n := r.Status & 0x0f
	if n == 0x0f {
		return 0, true
	}
	return n, n <= 2
}
