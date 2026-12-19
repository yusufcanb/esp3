package eep_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"testing"

	"github.com/yusufcanb/esp3"
	"github.com/yusufcanb/esp3/eep"
)

type vector struct {
	EEP   string
	Frame string
	eep.Selector
	Fields []eep.Reading
}

func vectors[T any](t testing.TB, name string) []T {
	t.Helper()
	buf, err := os.ReadFile("../testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var all []T
	if err := json.Unmarshal(buf, &all); err != nil {
		t.Fatal(err)
	}
	return all
}

func profile(t testing.TB, name string) eep.Profile {
	t.Helper()
	p, err := eep.ParseProfile(name)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func radio(t testing.TB, frame string) esp3.Radio {
	t.Helper()
	wire, err := hex.DecodeString(frame)
	if err != nil {
		t.Fatal(err)
	}
	packet, rest, err := esp3.Parse(wire)
	if err != nil || len(rest) != 0 {
		t.Fatalf("parse frame: %v, remaining %x", err, rest)
	}
	r, err := packet.Radio()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestProfileVectors(t *testing.T) {
	cases := vectors[vector](t, "profiles")
	profiles := map[string]bool{}
	fields := 0
	for _, tc := range cases {
		profiles[tc.EEP] = true
		fields += len(tc.Fields)
		t.Run(fmt.Sprintf("%s/d%d/c%d", tc.EEP, tc.Direction, tc.Command), func(t *testing.T) {
			p := profile(t, tc.EEP)
			r := radio(t, tc.Frame)
			before := bytes.Clone(r.Payload)
			got, err := p.DecodeWith(r, tc.Selector)
			if err != nil {
				t.Fatal(err)
			}
			checkReadings(t, got, tc.Fields)
			if tc.Direction == 0 {
				inferred, err := p.Decode(r)
				if err != nil || !reflect.DeepEqual(inferred, got) {
					t.Fatalf("automatic command selection: %v, %+v", err, inferred)
				}
			}
			if !bytes.Equal(before, r.Payload) {
				t.Fatal("decode changed the payload")
			}
			checkLayoutEncoding(t, p, tc, r)
		})
	}
	if len(profiles) != 57 || len(cases) != 68 || fields != 211 {
		t.Fatalf("compared %d profiles, %d layouts, %d fields", len(profiles), len(cases), fields)
	}
}

func checkReadings(t *testing.T, got, expected []eep.Reading) {
	t.Helper()
	if len(got) != len(expected) {
		t.Fatalf("got %d fields, want %d", len(got), len(expected))
	}
	for i, want := range expected {
		field := got[i]
		if v, ok := want.Value.(float64); ok {
			n, ok := field.Value.(float64)
			if !ok || math.IsNaN(n) || math.Abs(n-v) > 1e-10*max(1, math.Abs(v)) {
				t.Fatalf("%s value %#v, want %g", want.Shortcut, field.Value, v)
			}
			field.Value = v
		}
		if field != want {
			t.Errorf("field %d: got %#v, want %#v", i, field, want)
		}
	}
}

// Rebuild every layout from reference readings. Receive-only metadata and
// repeater bits are excluded. The transmit fixtures below cover full frames.
func checkLayoutEncoding(t *testing.T, p eep.Profile, tc vector, r esp3.Radio) {
	t.Helper()
	values := make(map[string]any)
	for _, f := range tc.Fields {
		switch f.Value.(type) {
		case string:
			// Range labels and repeated labels require the original enum code.
			values[f.Shortcut] = f.Raw
		default:
			values[f.Shortcut] = f.Value
		}
	}
	packet, err := p.Encode(eep.Transmission{Sender: r.Sender, Destination: r.Destination, Selector: tc.Selector, Learn: r.Learn(), Values: values})
	if err != nil {
		t.Fatal(err)
	}
	tx, err := packet.Radio()
	// Only profiles with T21 and NU carry status fields in this catalog.
	var status byte
	if _, ok := values["T21"]; ok {
		status = r.Status & 0x30
	}
	if err != nil || !bytes.Equal(tx.Payload, r.Payload) || tx.Status != status {
		t.Errorf("encode: %x/%02x, want %x/%02x, %v", tx.Payload, tx.Status, r.Payload, status, err)
	}
}

func TestTransmitVectors(t *testing.T) {
	type transmit struct {
		Name, EEP, Sender, Destination, Frame string
		Learn                                 bool
		eep.Selector
		Values map[string]any
	}
	count := 0
	for _, tc := range vectors[transmit](t, "transmit") {
		if tc.EEP == "" {
			continue
		} // raw frames are tested in the framing package
		count++
		t.Run(tc.Name, func(t *testing.T) {
			sender, err := esp3.ParseID(tc.Sender)
			if err != nil {
				t.Fatal(err)
			}
			dst, err := esp3.ParseID(tc.Destination)
			if err != nil {
				t.Fatal(err)
			}
			packet, err := profile(t, tc.EEP).Encode(eep.Transmission{Sender: sender, Destination: dst, Learn: tc.Learn, Selector: tc.Selector, Values: tc.Values})
			if err != nil {
				t.Fatal(err)
			}
			wire, err := packet.MarshalBinary()
			if err != nil || fmt.Sprintf("%X", wire) != tc.Frame {
				t.Fatalf("frame %X, want %s, error %v", wire, tc.Frame, err)
			}
		})
	}
	if count != 13 {
		t.Fatalf("compared %d transmit frames", count)
	}
}
