package eep_test

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/yusufcanb/esp3"
	"github.com/yusufcanb/esp3/eep"
)

func TestProfileID(t *testing.T) {
	if got := profile(t, "a5-02-1b").String(); got != "A5-02-1B" {
		t.Fatal(got)
	}
	for _, id := range []string{"", "A50205", "D2-1-01", "0xA5-02-05", "A5-02-05 ", "F6:02:02", "DD-EE-FF", "A5-02-ZZ"} {
		if _, err := eep.ParseProfile(id); !errors.Is(err, eep.ErrProfile) {
			t.Fatalf("ID %q: %v", id, err)
		}
	}
	if _, err := (eep.Profile{}).Decode(esp3.Radio{}); !errors.Is(err, eep.ErrProfile) {
		t.Fatal(err)
	}
	if _, err := (eep.Profile{}).Encode(eep.Transmission{}); !errors.Is(err, eep.ErrProfile) {
		t.Fatal(err)
	}
}

func TestDecodeErrors(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		rorg     esp3.RORG
		data     []byte
		sel      eep.Selector
		want     error
	}{
		{"wrong format", "D5-00-01", esp3.RORGRPS, []byte{9}, eep.Selector{}, esp3.ErrInvalidData},
		{"short temperature", "A5-02-05", esp3.RORG4BS, []byte{0, 0, 85}, eep.Selector{}, eep.ErrLayout},
		{"trailing data", "D5-00-01", esp3.RORG1BS, []byte{9, 1}, eep.Selector{}, eep.ErrLayout},
		{"direction required", "A5-20-01", esp3.RORG4BS, []byte{1, 2, 3, 8}, eep.Selector{}, eep.ErrLayout},
		{"extra direction", "D5-00-01", esp3.RORG1BS, []byte{9}, eep.Selector{Direction: 1}, eep.ErrLayout},
		{"unknown command", "D2-01-01", esp3.RORGVLD, []byte{3, 0, 0}, eep.Selector{}, eep.ErrLayout},
		{"conflicting command", "D2-01-01", esp3.RORGVLD, []byte{1, 0, 0}, eep.Selector{Command: 4}, eep.ErrLayout},
		{"long command in short layout", "D2-05-00", esp3.RORGVLD, []byte{1}, eep.Selector{}, eep.ErrLayout},
		{"truncated ADT", "F6-01-01", esp3.RORGADT, []byte{0xf6}, eep.Selector{}, esp3.ErrInvalidData},
		{"unknown rocker code", "F6-02-01", esp3.RORGRPS, []byte{0x0e}, eep.Selector{}, eep.ErrValue},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := esp3.Radio{RORG: tc.rorg, Payload: tc.data}
			got, err := profile(t, tc.id).DecodeWith(r, tc.sel)
			if got != nil || !errors.Is(err, tc.want) {
				t.Fatalf("got %+v and %v, want %v", got, err, tc.want)
			}
		})
	}
}

func TestAddressedCommand(t *testing.T) {
	p := profile(t, "D2-05-00")
	pkt, err := esp3.NewRadioPacket(esp3.RORGADT, []byte{0xd2, 2}, 1, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	r, err := pkt.Radio()
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.Decode(r)
	if err != nil || len(got) != 2 || got[1].Shortcut != "CMD" || got[1].Value != "Command ID 2" || !bytes.Equal(r.Payload, []byte{0xd2, 2}) {
		t.Fatalf("ADT decode: %+v, %v", got, err)
	}
}

func TestEncodeErrors(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		sel      eep.Selector
		key      string
		value    any
		want     error
	}{
		{"missing command", "D2-01-01", eep.Selector{}, "CMD", 1, eep.ErrLayout},
		{"missing weekday", "A5-13-01", eep.Selector{Command: 4}, "HR", 12, eep.ErrValue},
		{"missing day", "A5-13-01", eep.Selector{Command: 3}, "MTH", 6, eep.ErrValue},
		{"missing month", "A5-13-01", eep.Selector{Command: 3}, "DY", 1, eep.ErrValue},
		{"ambiguous label", "D2-05-00", eep.Selector{Command: 1}, "LOCK", "Reserved", eep.ErrValue},
		{"unsupported direction", "A5-20-01", eep.Selector{Direction: 3}, "SP", 3, eep.ErrLayout},
		{"conflicting command", "D2-01-01", eep.Selector{Command: 1}, "CMD", 4, eep.ErrValue},
		{"unknown field", "D5-00-01", eep.Selector{}, "co", "open", eep.ErrValue},
		{"label case", "D5-00-01", eep.Selector{}, "CO", "OPEN", eep.ErrValue},
		{"fractional code", "D5-00-01", eep.Selector{}, "CO", 0.9, eep.ErrValue},
		{"overflow code", "D5-00-01", eep.Selector{}, "CO", 2, eep.ErrValue},
		{"negative code", "D5-00-01", eep.Selector{}, "CO", -1, eep.ErrValue},
		{"unknown code", "F6-05-02", eep.Selector{}, "SMO", 2, eep.ErrValue},
		{"status type", "F6-02-01", eep.Selector{}, "T21", "true", eep.ErrValue},
		{"out of range", "A5-02-05", eep.Selector{}, "TMP", 41, eep.ErrValue},
		{"missing value", "A5-02-05", eep.Selector{}, "TMP", nil, eep.ErrValue},
		{"not a number", "A5-02-05", eep.Selector{}, "TMP", math.NaN(), eep.ErrValue},
		{"infinite", "A5-02-05", eep.Selector{}, "TMP", math.Inf(1), eep.ErrValue},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := eep.Transmission{Selector: tc.sel, Sender: 1, Destination: esp3.Broadcast, Values: map[string]any{tc.key: tc.value}}
			pkt, err := profile(t, tc.id).Encode(req)
			if !errors.Is(err, tc.want) || len(pkt.Data) != 0 {
				t.Fatalf("got %+v, %v; want %v", pkt, err, tc.want)
			}
		})
	}
}

func TestScaleAndTimer(t *testing.T) {
	for _, tc := range []struct {
		id      string
		command byte
		key     string
		value   any
		payload []byte
	}{
		{"A5-02-05", 0, "TMP", float32(0), []byte{0, 0, 255, 8}},
		{"A5-02-05", 0, "TMP", 40, []byte{0, 0, 0, 8}},
		{"A5-02-05", 0, "TMP", 20, []byte{0, 0, 127, 8}}, // 127.5 truncates
		{"A5-12-01", 0, "MR", uint32(0xffffff), []byte{255, 255, 255, 8}},
		{"A5-38-08", 1, "TIM", 0.0, []byte{1, 0, 0, 8}},
		{"A5-38-08", 1, "TIM", 2184.4999999999995, []byte{1, 0x55, 0x55, 8}},
		{"A5-13-01", 6, "LAT(MSB)", 1, []byte{0x10, 0, 0, 0x68}},
		{"D2-05-00", 3, "CHN", 0, []byte{3}},
		{"D2-05-00", 1, "LOCK", 6, []byte{0, 0, 6, 1}},
		{"D2-14-41", 0, "ILL", 100000, []byte{0, 0, 0x30, 0xd4, 0, 0, 0, 0, 0}},
	} {
		req := eep.Transmission{Sender: 1, Destination: esp3.Broadcast, Selector: eep.Selector{Command: tc.command}, Values: map[string]any{tc.key: tc.value}}
		p, err := profile(t, tc.id).Encode(req)
		if err != nil {
			t.Fatal(err)
		}
		r, err := p.Radio()
		if err != nil || !bytes.Equal(r.Payload, tc.payload) {
			t.Errorf("%s %s=%v: got %x, want %x (%v)", tc.id, tc.key, tc.value, r.Payload, tc.payload, err)
		}
		if tc.key == "TIM" {
			got, err := profile(t, tc.id).Decode(r)
			if err != nil || len(got) < 2 || got[1].Shortcut != "TIM" || got[1].Value != tc.value {
				t.Errorf("timer round trip: %+v, %v", got, err)
			}
		}
	}
}

// Python rounds the product before adding the 0.1 second offset. A fused
// multiply-add would decode tick 43 as 4.3 and encode this reading as 42.
func TestTimerPrecision(t *testing.T) {
	p := profile(t, "A5-38-08")
	const seconds = 4.299999999999999
	r := esp3.Radio{RORG: esp3.RORG4BS, Payload: []byte{1, 0, 43, 8}}
	fields, err := p.Decode(r)
	if err != nil || len(fields) < 2 || fields[1].Shortcut != "TIM" || fields[1].Value != seconds {
		t.Fatalf("timer decode: %+v, %v", fields, err)
	}
	for _, tc := range []struct {
		value float64
		tick  byte
	}{
		{seconds, 43},
		// Values genuinely below a tick still truncate.
		{math.Nextafter(seconds, 0), 42},
	} {
		packet, err := p.Encode(eep.Transmission{
			Sender: 1, Destination: esp3.Broadcast, Selector: eep.Selector{Command: 1},
			Values: map[string]any{"TIM": tc.value},
		})
		if err != nil {
			t.Fatal(err)
		}
		got, err := packet.Radio()
		if err != nil || !bytes.Equal(got.Payload, []byte{1, 0, tc.tick, 8}) {
			t.Fatalf("timer %g: got %x, want tick %d: %v", tc.value, got.Payload, tc.tick, err)
		}
	}
}

func ExampleProfile_Decode() {
	p, err := eep.ParseProfile("A5-09-09")
	if err != nil {
		fmt.Println(err)
		return
	}
	r := esp3.Radio{RORG: esp3.RORG4BS, Payload: []byte{0, 0, 102, 8}}
	readings, err := p.Decode(r)
	if err != nil {
		fmt.Println(err)
		return
	}
	for _, f := range readings {
		fmt.Println(f.Shortcut, f.Value, f.Unit)
	}
	// Output: CO2 800 ppm
}

func ExampleProfile_Encode() {
	p, err := eep.ParseProfile("D2-01-01")
	if err != nil {
		fmt.Println(err)
		return
	}
	packet, err := p.Encode(eep.Transmission{
		Sender: 0x01020304, Destination: 0x11223344,
		Selector: eep.Selector{Command: 1},
		Values:   map[string]any{"DV": 0, "IO": 30, "OV": 100},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("%X\n", packet.Data)
	// Output: D2011E640102030400
}
