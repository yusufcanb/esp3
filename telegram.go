package esp3

import (
	"errors"
	"slices"
)

var (
	// ErrPacketType means the requested view does not match the packet type.
	ErrPacketType = errors.New("esp3: unexpected packet type")
	// ErrInvalidData means a frame cannot be interpreted as the requested telegram.
	ErrInvalidData = errors.New("esp3: invalid telegram data")
)

// ReturnCode is the first data byte of a RESPONSE. Unknown codes are preserved.
type ReturnCode byte

const (
	ReturnOK               ReturnCode = 0x00
	ReturnError            ReturnCode = 0x01
	ReturnNotSupported     ReturnCode = 0x02
	ReturnWrongParam       ReturnCode = 0x03
	ReturnOperationDenied  ReturnCode = 0x04
	ReturnLockSet          ReturnCode = 0x05
	ReturnBufferTooSmall   ReturnCode = 0x06
	ReturnNoFreeBuffer     ReturnCode = 0x07
	ReturnBaseIDOutOfRange ReturnCode = 0x90
	ReturnBaseIDMaxReached ReturnCode = 0x91
)

// Response separates a controller return code from its command-specific bytes.
type Response struct {
	Code           ReturnCode
	Data, Optional []byte
}

// Response returns a view into p. A nonzero controller return code is
// available to callers in Response.Code.
func (p Packet) Response() (Response, error) {
	if p.Type != TypeResponse {
		return Response{}, ErrPacketType
	}
	if len(p.Data) == 0 {
		return Response{}, ErrInvalidData
	}
	return Response{
		Code:     ReturnCode(p.Data[0]),
		Data:     slices.Clip(p.Data[1:]),
		Optional: slices.Clip(p.Optional),
	}, nil
}

// EventCode is the first data byte of an EVENT. Unknown codes are preserved.
type EventCode byte

const (
	EventReclaimFailed     EventCode = 0x01
	EventConfirmLearn      EventCode = 0x02
	EventLearnAck          EventCode = 0x03
	EventReady             EventCode = 0x04
	EventSecureDevices     EventCode = 0x05
	EventDutyCycleLimit    EventCode = 0x06
	EventTransmitFailed    EventCode = 0x07
	EventTxDone            EventCode = 0x08
	EventLearnModeDisabled EventCode = 0x09
)

// Event separates an event code from its event-specific bytes.
type Event struct {
	Code           EventCode
	Data, Optional []byte
}

// Event returns a view into p.
func (p Packet) Event() (Event, error) {
	if p.Type != TypeEvent {
		return Event{}, ErrPacketType
	}
	if len(p.Data) == 0 {
		return Event{}, ErrInvalidData
	}
	return Event{
		Code:     EventCode(p.Data[0]),
		Data:     slices.Clip(p.Data[1:]),
		Optional: slices.Clip(p.Optional),
	}, nil
}
