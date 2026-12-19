package esp3

import (
	"errors"
	"fmt"
)

// TeachInProfile identifies the equipment profile and manufacturer advertised
// by a 4BS or Universal Teach-In telegram. Decoding readings is a separate step.
type TeachInProfile struct {
	RORG         RORG
	Func, Type   byte
	Manufacturer uint16
}

// Learn reports teach-in eligibility. RPS and VLD are always eligible.
// UTE deletions, replies and unknown formats are ineligible. Use
// TeachInProfile to check for an advertised EEP.
func (r Radio) Learn() bool {
	switch r.RORG {
	case RORGRPS, RORGVLD:
		return true
	case RORG1BS:
		return len(r.Payload) == 1 && r.Payload[0]&0x08 == 0
	case RORG4BS:
		return len(r.Payload) == 4 && r.Payload[3]&0x08 == 0
	case RORGUTE:
		u, err := r.UTE()
		return err == nil && !u.IsResponse && u.Request != UTEDelete
	default:
		return false
	}
}

// TeachInProfile returns the embedded EEP, if present. A 4BS learn telegram
// with DB0 bit 7 clear carries no profile.
func (r Radio) TeachInProfile() (TeachInProfile, bool) {
	b := r.Payload
	switch r.RORG {
	case RORG4BS:
		if r.Learn() && b[3]&0x80 != 0 {
			// DB3..DB1 contain FUNC (6 bits), TYPE (7) and manufacturer (11).
			return TeachInProfile{
				RORG:         RORG4BS,
				Func:         b[0] >> 2,
				Type:         (b[0]&3)<<5 | b[1]>>3,
				Manufacturer: uint16(b[1]&7)<<8 | uint16(b[2]),
			}, true
		}
	case RORGUTE:
		u, err := r.UTE()
		return u.Profile, err == nil
	}
	return TeachInProfile{}, false
}

// UTERequest is the requested action in a Universal Teach-In query.
type UTERequest byte

const (
	UTETeachIn     UTERequest = 0
	UTEDelete      UTERequest = 1
	UTEUnspecified UTERequest = 2
)

// UTEResult is the result carried by a Universal Teach-In response.
type UTEResult byte

const (
	UTERejected        UTEResult = 0
	UTETeachInAccepted UTEResult = 1
	UTEDeleteAccepted  UTEResult = 2
	UTEUnsupportedEEP  UTEResult = 3
)

// UTE describes a Universal Teach-In query or response.
type UTE struct {
	Bidirectional    bool
	Channel          byte // 0xFF denotes all channels.
	Profile          TeachInProfile
	IsResponse       bool
	ResponseExpected bool       // Only meaningful for a query.
	Request          UTERequest // Only meaningful for a query.
	Result           UTEResult  // Only meaningful for a response.
}

// UTE decodes the seven bytes DB6..DB0. The control byte assigns different
// meanings to bits 5 and 4 for queries and responses.
func (r Radio) UTE() (UTE, error) {
	if r.RORG != RORGUTE {
		return UTE{}, ErrPacketType
	}
	b := r.Payload
	if len(b) != 7 || b[3]&0xf8 != 0 {
		return UTE{}, fmt.Errorf("%w: invalid UTE payload", ErrInvalidData)
	}
	u := UTE{
		Bidirectional: b[0]&0x80 != 0,
		Channel:       b[1],
		Profile: TeachInProfile{
			RORG: RORG(b[6]), Func: b[5], Type: b[4],
			Manufacturer: uint16(b[3])<<8 | uint16(b[2]),
		},
	}
	code := b[0] >> 4 & 3
	switch b[0] & 0x0f {
	case 0:
		if code == 3 {
			return UTE{}, fmt.Errorf("%w: reserved UTE request", ErrInvalidData)
		}
		u.Request = UTERequest(code)
		u.ResponseExpected = b[0]&0x40 == 0
	case 1:
		if b[0]&0x40 != 0 {
			return UTE{}, fmt.Errorf("%w: reserved UTE response bit", ErrInvalidData)
		}
		u.IsResponse = true
		u.Result = UTEResult(code)
	default:
		return UTE{}, fmt.Errorf("%w: unknown UTE command", ErrInvalidData)
	}
	return u, nil
}

// ErrNoUTEReply means the telegram is a response or requests no response.
var ErrNoUTEReply = errors.New("esp3: no UTE response requested")

// UTEResponse builds a reply addressed to the querying device. It preserves
// the requested communication direction and echoes DB5..DB0. Nothing is sent.
func (r Radio) UTEResponse(sender ID, result UTEResult) (Packet, error) {
	u, err := r.UTE()
	if err != nil {
		return Packet{}, err
	}
	if u.IsResponse || !u.ResponseExpected {
		return Packet{}, ErrNoUTEReply
	}
	if r.Sender == Broadcast {
		return Packet{}, fmt.Errorf("%w: cannot address UTE reply to broadcast", ErrInvalidData)
	}
	if result > UTEUnsupportedEEP ||
		(u.Request == UTETeachIn && result == UTEDeleteAccepted) ||
		(u.Request == UTEDelete && result == UTETeachInAccepted) {
		return Packet{}, fmt.Errorf("%w: incompatible UTE result", ErrInvalidData)
	}
	var payload [7]byte
	payload[0] = r.Payload[0]&0x80 | byte(result)<<4 | 1
	copy(payload[1:], r.Payload[1:])
	return NewRadioPacket(RORGUTE, payload[:], sender, r.Sender, 0)
}
