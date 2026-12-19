package eep_test

import (
	"testing"

	"github.com/yusufcanb/esp3"
	"github.com/yusufcanb/esp3/eep"
)

func BenchmarkDecodeMultisensor(b *testing.B) {
	p := profile(b, "D2-14-41")
	for _, tc := range vectors[vector](b, "profiles") {
		if tc.EEP != p.String() {
			continue
		}
		r := radio(b, tc.Frame)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := p.Decode(r); err != nil {
				b.Fatal(err)
			}
		}
		return
	}
	b.Fatal("missing D2-14-41 fixture")
}

func BenchmarkEncodeActuator(b *testing.B) {
	p := profile(b, "D2-01-01")
	tx := eep.Transmission{
		Sender: 0xff800000, Destination: esp3.ID(0x01020304),
		Selector: eep.Selector{Command: 1},
		Values:   map[string]any{"DV": 0, "IO": 30, "OV": 100},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := p.Encode(tx); err != nil {
			b.Fatal(err)
		}
	}
}
