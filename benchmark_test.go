package esp3_test

import (
	"bytes"
	"testing"

	"github.com/yusufcanb/esp3"
)

func BenchmarkFraming(b *testing.B) {
	for _, tc := range vectors[packetVector](b, "packets") {
		if tc.Name != "temperature" && tc.Name != "opaque_256_bytes" {
			continue
		}
		wire := unhex(b, tc.Frame)
		p, rest, err := esp3.Parse(wire)
		if err != nil || len(rest) != 0 {
			b.Fatalf("invalid fixture %q: %v", tc.Name, err)
		}
		b.Run("Parse/"+tc.Name, func(b *testing.B) {
			b.SetBytes(int64(len(wire)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, _, err := esp3.Parse(wire); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run("Marshal/"+tc.Name, func(b *testing.B) {
			b.SetBytes(int64(len(wire)))
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := p.MarshalBinary(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// One operation includes a new stream decoder and the entire profile corpus.
func BenchmarkProfileStream(b *testing.B) {
	cases := vectors[packetVector](b, "profiles")
	var stream []byte
	for _, tc := range cases {
		stream = append(stream, unhex(b, tc.Frame)...)
	}
	b.SetBytes(int64(len(stream)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d := esp3.NewDecoder(bytes.NewReader(stream))
		for range cases {
			if _, err := d.Decode(); err != nil {
				b.Fatal(err)
			}
		}
	}
}
