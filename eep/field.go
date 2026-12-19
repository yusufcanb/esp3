package eep

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
)

func (f *field) source(data, status []byte) []byte {
	if f.XMLName.Local == "status" {
		return status
	}
	return data
}

// Offsets run from the most significant bit of the first byte. The layout
// and packet lengths have already been checked before these operations.
func (f *field) read(data []byte) uint32 {
	var raw uint32
	for bit := f.Offset; bit < f.Offset+f.Size; bit++ {
		raw = raw<<1 | uint32(data[bit/8]>>(7-bit%8)&1)
	}
	return raw
}

func (f *field) write(data []byte, raw uint32) {
	for bit := f.Offset + f.Size - 1; bit >= f.Offset; bit-- {
		mask := byte(1) << (7 - bit%8)
		data[bit/8] &= ^mask
		if raw&1 != 0 {
			data[bit/8] |= mask
		}
		raw >>= 1
	}
}

func (f *field) scaled(raw float64) float64 {
	// A5-38-08 uses zero for "no time specified". Applying its 0.1 s
	// scale at zero would leave a tiny nonzero floating point residue.
	if f.Shortcut == "TIM" && raw == 0 {
		return 0
	}
	r, s := f.Range, f.Scale
	// Match Python's rounding between multiply and add. The explicit
	// conversion prevents fusion on ARM64, where a one-bit difference
	// can change the raw tick chosen by encode.
	step := (s.Max - s.Min) / (r.Max - r.Min)
	return float64(step*(raw-r.Min)) + s.Min
}

func (f *field) decode(raw uint32) (any, error) {
	switch f.XMLName.Local {
	case "status":
		return raw != 0, nil
	case "value":
		return f.scaled(float64(raw)), nil
	default: // enum
		for _, item := range f.Items {
			if item.Value == raw {
				return item.Description, nil
			}
		}
		for _, entry := range f.Ranges {
			if entry.Start <= raw && raw <= entry.End {
				return strings.ReplaceAll(entry.Description, "{value}", strconv.FormatUint(uint64(raw), 10)), nil
			}
		}
		return nil, fmt.Errorf("%w: undefined enum code %d", ErrValue, raw)
	}
}

func (f *field) encode(value any) (uint32, error) {
	switch f.XMLName.Local {
	case "status":
		b, ok := value.(bool)
		if !ok {
			return 0, fmt.Errorf("%w: expected bool", ErrValue)
		}
		if b {
			return 1, nil
		}
		return 0, nil
	case "value":
		x, ok := number(value)
		if !ok {
			return 0, fmt.Errorf("%w: expected a finite number", ErrValue)
		}
		r, s := f.Range, f.Scale
		if x < min(s.Min, s.Max) || x > max(s.Min, s.Max) {
			// A5-38-08 reserves zero for "no time specified".
			if f.Shortcut == "TIM" && x == 0 {
				return 0, nil
			}
			return 0, fmt.Errorf("%w: %g outside scale %g to %g", ErrValue, x, s.Min, s.Max)
		}
		raw := (x-s.Min)*(r.Max-r.Min)/(s.Max-s.Min) + r.Min
		// Recover an exact reading even if the inverse calculation loses a
		// fraction of a tick. Otherwise truncate like Python's int().
		if nearest := math.Round(raw); f.scaled(nearest) == x {
			return uint32(nearest), nil
		}
		return uint32(math.Trunc(raw)), nil
	default: // enum
		if label, ok := value.(string); ok {
			var code uint32
			found := false
			for _, item := range f.Items {
				if item.Description == label {
					if found {
						return 0, fmt.Errorf("%w: ambiguous enum label %q, use a numeric code", ErrValue, label)
					}
					code, found = item.Value, true
				}
			}
			if found {
				return code, nil
			}
			return 0, fmt.Errorf("%w: unknown enum label %q", ErrValue, label)
		}
		n, ok := number(value)
		if !ok || n < 0 || n >= math.Ldexp(1, f.Size) || n != math.Trunc(n) {
			return 0, fmt.Errorf("%w: expected an enum code or label", ErrValue)
		}
		raw := uint32(n)
		_, err := f.decode(raw)
		return raw, err
	}
}

// Accept ordinary Go integer and floating point types, including the
// float64 values produced when decoding a JSON object into map[string]any.
func number(value any) (float64, bool) {
	v := reflect.ValueOf(value)
	switch v.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(v.Int()), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(v.Uint()), true
	case reflect.Float32, reflect.Float64:
		n := v.Float()
		return n, !math.IsNaN(n) && !math.IsInf(n, 0)
	}
	return 0, false
}
