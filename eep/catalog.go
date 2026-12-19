// Package eep decodes and builds ERP1 telegrams using EnOcean Equipment Profiles.
package eep

import (
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/yusufcanb/esp3"
	"github.com/yusufcanb/esp3/enocean/protocol"
)

// The catalog is parsed once on the first lookup. Nothing in the framing
// package imports the catalog or depends on its initialization.
var catalog = sync.OnceValues(func() (map[string]Profile, error) {
	return loadCatalog(protocol.Catalog())
})

type hexByte byte

func (b *hexByte) UnmarshalText(text []byte) error {
	n, err := strconv.ParseUint(string(text), 0, 8)
	if err != nil {
		return err
	}
	*b = hexByte(n)
	return nil
}

type document struct {
	XMLName   xml.Name `xml:"telegrams"`
	Telegrams []struct {
		RORG   hexByte `xml:"rorg,attr"`
		Groups []struct {
			Func     hexByte `xml:"func,attr"`
			Profiles []struct {
				Type    hexByte  `xml:"type,attr"`
				Command *field   `xml:"command"`
				Layouts []layout `xml:"data"`
			} `xml:"profile"`
		} `xml:"profiles"`
	} `xml:"telegram"`
}

type layout struct {
	Direction    byte    `xml:"direction,attr"`
	Command      byte    `xml:"command,attr"`
	Bytes        int     `xml:"bits,attr"`
	Fields       []field `xml:",any"` // preserve the order of mixed element types
	byShortcut   map[string]*field
	required     []string
	commandField *field
}

type field struct {
	XMLName     xml.Name
	Shortcut    string   `xml:"shortcut,attr"`
	Description string   `xml:"description,attr"`
	Unit        string   `xml:"unit,attr"`
	Offset      int      `xml:"offset,attr"`
	Size        int      `xml:"size,attr"`
	Range       interval `xml:"range"`
	Scale       interval `xml:"scale"`
	Items       []struct {
		Value       uint32 `xml:"value,attr"`
		Description string `xml:"description,attr"`
	} `xml:"item"`
	Ranges []struct {
		Start       uint32 `xml:"start,attr"`
		End         uint32 `xml:"end,attr"`
		Description string `xml:"description,attr"`
	} `xml:"rangeitem"`
}

type interval struct {
	Min float64 `xml:"min"`
	Max float64 `xml:"max"`
}

func loadCatalog(data string) (map[string]Profile, error) {
	var doc document
	if err := xml.NewDecoder(strings.NewReader(data)).Decode(&doc); err != nil {
		return nil, fmt.Errorf("eep: catalog: %w", err)
	}
	out := make(map[string]Profile)
	for _, t := range doc.Telegrams {
		for _, g := range t.Groups {
			for _, p := range g.Profiles {
				name := fmt.Sprintf("%02X-%02X-%02X", t.RORG, g.Func, p.Type)
				if _, exists := out[name]; exists || len(p.Layouts) == 0 {
					return nil, fmt.Errorf("eep: duplicate or empty profile %s", name)
				}
				rorg := esp3.RORG(t.RORG)
				seen := make(map[Selector]bool)
				for i := range p.Layouts {
					l := &p.Layouts[i]
					key := Selector{Direction: l.Direction, Command: l.Command}
					if seen[key] {
						return nil, fmt.Errorf("eep: duplicate layout in %s", name)
					}
					seen[key] = true
					if err := l.prepare(rorg, p.Command); err != nil {
						return nil, fmt.Errorf("eep: %s: %w", name, err)
					}
				}
				out[name] = Profile{name: name, rorg: rorg, layouts: p.Layouts}
			}
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("eep: empty catalog")
	}
	return out, nil
}

// Validate every bit span once, before a telegram can reach the bit readers.
func (l *layout) prepare(rorg esp3.RORG, command *field) error {
	switch rorg {
	case esp3.RORGRPS, esp3.RORG1BS:
		l.Bytes = 1
	case esp3.RORG4BS:
		l.Bytes = 4
	case esp3.RORGVLD:
		// For VLD the XML's "bits" is a byte count. D2-14-41 omits it.
		if l.Bytes == 0 {
			for _, f := range l.Fields {
				if f.XMLName.Local != "status" {
					l.Bytes = max(l.Bytes, (f.Offset+f.Size+7)/8)
				}
			}
		}
	default:
		return fmt.Errorf("unsupported RORG %02X", rorg)
	}
	if l.Bytes < 1 || l.Bytes > 14 || len(l.Fields) == 0 {
		return fmt.Errorf("invalid layout size")
	}
	l.commandField = command
	l.byShortcut = make(map[string]*field, len(l.Fields))
	// Refuse overlapping writes regardless of map iteration order.
	var dataBits [14 * 8]bool
	var statusBits [8]bool
	if rorg == esp3.RORG1BS || rorg == esp3.RORG4BS {
		dataBits[l.Bytes*8-4] = true // LRN
	}
	for i := range l.Fields {
		f := &l.Fields[i]
		if f.Shortcut == "" || l.byShortcut[f.Shortcut] != nil || !f.fits(l.Bytes*8) {
			return fmt.Errorf("invalid field %q", f.Shortcut)
		}
		l.byShortcut[f.Shortcut] = f
		// Short D2-05-00 messages put CMD at bit 4 instead of bit 28.
		if command != nil && f.Shortcut == command.Shortcut {
			l.commandField = f
		}
		used := dataBits[:]
		switch f.XMLName.Local {
		case "status":
			used = statusBits[:]
			if f.Size != 1 || !f.fits(8) {
				return fmt.Errorf("invalid status bit %q", f.Shortcut)
			}
		case "value":
			if !f.Range.valid() || !f.Scale.valid() || min(f.Range.Min, f.Range.Max) < 0 || max(f.Range.Min, f.Range.Max) >= math.Ldexp(1, f.Size) {
				return fmt.Errorf("invalid scale or range for %q", f.Shortcut)
			}
			// A zero day or month is invalid. The timer has a separate zero code.
			if min(f.Range.Min, f.Range.Max) > 0 && f.Shortcut != "TIM" {
				l.required = append(l.required, f.Shortcut)
			}
		case "enum":
			if len(f.Items) == 0 && len(f.Ranges) == 0 {
				return fmt.Errorf("empty enum %q", f.Shortcut)
			}
			limit := uint64(1) << f.Size
			for _, item := range f.Items {
				if uint64(item.Value) >= limit {
					return fmt.Errorf("invalid item for %q", f.Shortcut)
				}
			}
			for _, r := range f.Ranges {
				if r.Start > r.End || uint64(r.End) >= limit {
					return fmt.Errorf("invalid range for %q", f.Shortcut)
				}
			}
			if _, err := f.decode(0); err != nil && f != l.commandField {
				l.required = append(l.required, f.Shortcut)
			}
		default:
			return fmt.Errorf("unknown field type %q", f.XMLName.Local)
		}
		if !f.reserve(used) {
			return fmt.Errorf("overlapping field %q", f.Shortcut)
		}
	}
	if (l.commandField == nil) != (l.Command == 0) {
		return fmt.Errorf("inconsistent command definition")
	}
	if cmd := l.commandField; cmd != nil {
		if !cmd.fits(l.Bytes*8) || uint64(l.Command) >= uint64(1)<<cmd.Size {
			return fmt.Errorf("invalid command %d", l.Command)
		}
		// A profile-level command can sit outside the declared data fields.
		if cmd == command && !cmd.reserve(dataBits[:]) {
			return fmt.Errorf("overlapping command %d", l.Command)
		}
	}
	return nil
}

func (f *field) reserve(used []bool) bool {
	for i := f.Offset; i < f.Offset+f.Size; i++ {
		if used[i] {
			return false
		}
		used[i] = true
	}
	return true
}

func (f *field) fits(bits int) bool {
	return f.Size >= 1 && f.Size <= 32 && f.Offset >= 0 && f.Offset <= bits-f.Size
}

func (i interval) valid() bool {
	return i.Min != i.Max && !math.IsInf(i.Max-i.Min, 0) && !math.IsNaN(i.Max-i.Min)
}
