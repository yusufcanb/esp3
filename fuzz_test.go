package esp3_test

import (
	"bytes"
	"io"
	"testing"

	"github.com/yusufcanb/esp3"
)

// Check both entry points on the same input, including recovery after errors.
func FuzzDecode(f *testing.F) {
	for _, tc := range vectors[packetVector](f, "packets") {
		f.Add(unhex(f, tc.Frame))
	}
	for _, tc := range vectors[streamVector](f, "streams") {
		f.Add(unhex(f, tc.Input))
	}
	f.Add(unhex(f, "550001000570085500010004770107"))
	f.Add(unhex(f, "55000000051b00"))
	f.Fuzz(func(t *testing.T, input []byte) {
		d := esp3.NewDecoder(bytes.NewReader(input))
		for {
			p, rest, err := esp3.Parse(input)
			got, decodeErr := d.Decode()
			if decodeErr != err {
				t.Fatalf("Decode: %v, Parse: %v", decodeErr, err)
			}
			checkPacket(t, got, p)
			switch err {
			case io.EOF, io.ErrUnexpectedEOF:
				return
			case esp3.ErrHeaderCRC, esp3.ErrDataCRC, esp3.ErrEmptyPacket:
				// Retry from the next candidate frame.
			case nil:
				start := bytes.IndexByte(input, 0x55)
				end := len(input) - len(rest)
				if start < 0 || start >= end || !bytes.Equal(marshal(t, p), input[start:end]) {
					t.Fatal("decoded packet does not reproduce the original frame")
				}
			default:
				t.Fatalf("unexpected error: %v", err)
			}
			if len(rest) >= len(input) {
				t.Fatal("parser made no progress")
			}
			input = rest
		}
	})
}

func FuzzRoundTrip(f *testing.F) {
	f.Add(byte(5), []byte{}, []byte{})
	f.Add(byte(5), []byte{8}, []byte{})
	f.Add(byte(0xff), []byte{0x55, 0x55}, []byte{0x55})
	f.Fuzz(func(t *testing.T, typ byte, data, optional []byte) {
		p := esp3.Packet{Type: esp3.PacketType(typ), Data: data, Optional: optional}
		if len(data) == 0 && len(optional) == 0 {
			if _, err := p.MarshalBinary(); err != esp3.ErrEmptyPacket {
				t.Fatalf("empty packet: %v", err)
			}
			return
		}
		if len(data) > 65535 || len(optional) > 255 {
			if _, err := p.MarshalBinary(); err != esp3.ErrPacketTooLarge {
				t.Fatalf("oversized packet: %v", err)
			}
			return
		}
		frame := marshal(t, p)
		got, rest, err := esp3.Parse(frame)
		if err != nil || len(rest) != 0 {
			t.Fatalf("round trip: %v, %d bytes left", err, len(rest))
		}
		checkPacket(t, got, p)
	})
}
