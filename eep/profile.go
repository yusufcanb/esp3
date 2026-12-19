package eep

import (
	"errors"
	"fmt"
	"strings"

	"github.com/yusufcanb/esp3"
)

var (
	// ErrProfile indicates an unknown or uninitialized equipment profile.
	ErrProfile = errors.New("eep: unknown profile")
	// ErrLayout indicates a missing or incompatible direction or command.
	ErrLayout = errors.New("eep: no matching layout")
	// ErrValue indicates an invalid field name, value or enum code.
	ErrValue = errors.New("eep: invalid field value")
)

// Profile is an immutable catalog entry, safe to reuse across goroutines.
type Profile struct {
	name    string
	rorg    esp3.RORG
	layouts []layout
}

// ParseProfile looks up a hexadecimal RORG-FUNC-TYPE such as "D2-14-41".
func ParseProfile(name string) (Profile, error) {
	profiles, err := catalog()
	if err != nil {
		return Profile{}, err
	}
	if len(name) == 8 {
		if p, ok := profiles[strings.ToUpper(name)]; ok {
			return p, nil
		}
	}
	return Profile{}, fmt.Errorf("%w: %q", ErrProfile, name)
}

// String returns the canonical uppercase profile identifier.
func (p Profile) String() string { return p.name }

// Selector identifies a layout in a profile with more than one message type.
// Set Direction for directional profiles and Command when building commands.
// Decode infers the command from the wire unless a specific one is required.
type Selector struct {
	Direction byte
	Command   byte
}

// Reading holds one field in XML order. Value is float64 for a measured
// quantity, string for an enum label, or bool for a telegram status bit.
type Reading struct {
	Shortcut    string
	Raw         uint32
	Value       any
	Description string
	Unit        string
}

// Decode reads a telegram, automatically matching command bits and length.
// Use DecodeWith for a directional profile such as A5-20-01.
func (p Profile) Decode(r esp3.Radio) ([]Reading, error) {
	return p.DecodeWith(r, Selector{})
}

// DecodeWith checks the requested selector against the telegram. An explicit
// ADT envelope is unwrapped without modifying the caller's radio or payload.
func (p Profile) DecodeWith(r esp3.Radio, sel Selector) ([]Reading, error) {
	if len(p.layouts) == 0 {
		return nil, ErrProfile
	}
	if r.RORG == esp3.RORGADT {
		if r.Destination == esp3.Broadcast || len(r.Payload) < 2 || len(r.Payload) > 10 {
			return nil, fmt.Errorf("%w: invalid ADT", esp3.ErrInvalidData)
		}
		r.RORG, r.Payload = esp3.RORG(r.Payload[0]), r.Payload[1:]
	}
	if r.RORG != p.rorg {
		return nil, fmt.Errorf("%w: profile %s cannot decode RORG %02X", esp3.ErrInvalidData, p, r.RORG)
	}
	for i := range p.layouts {
		l := &p.layouts[i]
		if len(r.Payload) != l.Bytes || l.Direction != sel.Direction || (sel.Command != 0 && l.Command != sel.Command) {
			continue
		}
		if l.commandField != nil && l.commandField.read(r.Payload) != uint32(l.Command) {
			continue
		}
		status := []byte{r.Status}
		result := make([]Reading, len(l.Fields))
		for j := range l.Fields {
			f := &l.Fields[j]
			raw := f.read(f.source(r.Payload, status))
			value, err := f.decode(raw)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", p, f.Shortcut, err)
			}
			result[j] = Reading{Shortcut: f.Shortcut, Raw: raw, Value: value, Description: f.Description, Unit: f.Unit}
		}
		return result, nil
	}
	return nil, fmt.Errorf("%w: %s, %d bytes, direction %d, command %d", ErrLayout, p, len(r.Payload), sel.Direction, sel.Command)
}

// Transmission describes a new radio telegram. Use esp3.Broadcast for all
// receivers. Values maps case-sensitive shortcuts to scaled numbers, exact
// enum labels or codes, and status booleans. Omitted fields start at zero.
// Fields with no code for zero require an explicit value.
type Transmission struct {
	Sender, Destination esp3.ID
	Selector            Selector
	Learn               bool // 1BS and 4BS only
	Values              map[string]any
}

// Encode builds a packet without sending it. The layout determines the
// command bits. Specify the command in Selector even if Values contains it.
func (p Profile) Encode(t Transmission) (esp3.Packet, error) {
	if len(p.layouts) == 0 {
		return esp3.Packet{}, ErrProfile
	}
	for i := range p.layouts {
		l := &p.layouts[i]
		if l.Command != t.Selector.Command || l.Direction != t.Selector.Direction {
			continue
		}
		for _, key := range l.required {
			if _, ok := t.Values[key]; !ok {
				return esp3.Packet{}, fmt.Errorf("%w: %s requires %q", ErrValue, p, key)
			}
		}
		data := make([]byte, l.Bytes)
		status := []byte{0}
		for key, v := range t.Values {
			f := l.byShortcut[key]
			if f == nil {
				return esp3.Packet{}, fmt.Errorf("%w: unknown shortcut %q in %s", ErrValue, key, p)
			}
			raw, err := f.encode(v)
			if err != nil {
				return esp3.Packet{}, fmt.Errorf("%s %s: %w", p, f.Shortcut, err)
			}
			if f == l.commandField && raw != uint32(l.Command) {
				return esp3.Packet{}, fmt.Errorf("%w: %s conflicts with command %d", ErrValue, f.Shortcut, l.Command)
			}
			f.write(f.source(data, status), raw)
		}
		if l.commandField != nil {
			l.commandField.write(data, uint32(l.Command))
		}
		if (p.rorg == esp3.RORG1BS || p.rorg == esp3.RORG4BS) && !t.Learn {
			data[len(data)-1] |= 0x08
		}
		return esp3.NewRadioPacket(p.rorg, data, t.Sender, t.Destination, status[0])
	}
	return esp3.Packet{}, fmt.Errorf("%w: %s, direction %d, command %d", ErrLayout, p, t.Selector.Direction, t.Selector.Command)
}
