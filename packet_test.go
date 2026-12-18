package esp3_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/yusufcanb/esp3"
)

func vectors[T any](t testing.TB, filename string) []T {
	t.Helper()
	data, err := os.ReadFile("testdata/" + filename + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []T
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatalf("no cases in %s", filename)
	}
	return cases
}

func unhex(t testing.TB, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func marshal(t testing.TB, p esp3.Packet) []byte {
	t.Helper()
	frame, err := p.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	return frame
}

type packetVector struct {
	Name, Frame, Data, Optional, EEP string
	Type                             esp3.PacketType
}

func checkPacket(t *testing.T, got, want esp3.Packet) {
	t.Helper()
	if got.Type != want.Type || !bytes.Equal(got.Data, want.Data) || !bytes.Equal(got.Optional, want.Optional) {
		t.Fatalf("packet mismatch: got type %02x, data (%d bytes) %.32x, optional %.32x; want type %02x, data (%d bytes) %.32x, optional %.32x",
			got.Type, len(got.Data), got.Data, got.Optional, want.Type, len(want.Data), want.Data, want.Optional)
	}
}

func TestReferenceFrames(t *testing.T) {
	for _, file := range []string{"packets", "transmit", "profiles"} {
		for _, tc := range vectors[packetVector](t, file) {
			t.Run(file+"/"+tc.Name+tc.EEP, func(t *testing.T) {
				frame := unhex(t, tc.Frame)
				p, rest, err := esp3.Parse(frame)
				if err != nil || len(rest) != 0 {
					t.Fatalf("Parse: %v, remaining %x", err, rest)
				}
				// Profile-based cases specify the wire frame but leave field
				// interpretation to the EEP package.
				if tc.EEP == "" {
					checkPacket(t, p, esp3.Packet{
						Type: tc.Type, Data: unhex(t, tc.Data), Optional: unhex(t, tc.Optional),
					})
				}
				if got := marshal(t, p); !bytes.Equal(got, frame) {
					t.Fatalf("encoded %x, want %x", got, frame)
				}
				decoded, err := esp3.NewDecoder(bytes.NewReader(frame)).Decode()
				if err != nil {
					t.Fatal(err)
				}
				checkPacket(t, decoded, p)
			})
		}
	}
}

func TestLengthLimits(t *testing.T) {
	empty := esp3.Packet{Type: esp3.TypeCommonCommand}
	if frame, err := empty.MarshalBinary(); err != esp3.ErrEmptyPacket || frame != nil {
		t.Fatalf("empty frame: got %x, %v", frame, err)
	}
	for _, p := range []esp3.Packet{
		{Type: esp3.TypeCommandAccepted, Data: []byte{0, 1}},
		{Type: esp3.TypeResponse, Optional: []byte{0x55}},
		{Type: 0xfe, Data: bytes.Repeat([]byte{0x55}, 65535), Optional: bytes.Repeat([]byte{0xab}, 255)},
	} {
		wire := marshal(t, p)
		parsed, rest, err := esp3.Parse(wire)
		if err != nil || len(rest) != 0 {
			t.Fatalf("Parse: %v, %d bytes left", err, len(rest))
		}
		checkPacket(t, parsed, p)
		decoded, err := esp3.NewDecoder(bytes.NewReader(wire)).Decode()
		if err != nil {
			t.Fatal(err)
		}
		checkPacket(t, decoded, p)
	}
	for _, p := range []esp3.Packet{{Data: make([]byte, 65536)}, {Optional: make([]byte, 256)}} {
		wire, err := p.MarshalBinary()
		if !errors.Is(err, esp3.ErrPacketTooLarge) || wire != nil {
			t.Fatalf("oversized packet returned %d bytes and %v", len(wire), err)
		}
	}
}

func TestPacketOwnership(t *testing.T) {
	p := esp3.Packet{Type: esp3.TypeResponse, Data: []byte{0, 1}, Optional: []byte{2}}
	wire := marshal(t, p)
	p.Data[0], p.Optional[0] = 3, 4
	original := bytes.Clone(wire)
	got, _, err := esp3.Parse(wire)
	if err != nil {
		t.Fatal(err)
	}
	checkPacket(t, got, esp3.Packet{Type: esp3.TypeResponse, Data: []byte{0, 1}, Optional: []byte{2}})
	got.Data = append(got.Data, 5)
	got.Optional = append(got.Optional, 6)
	if !bytes.Equal(wire, original) {
		t.Fatal("appending to a field changed the wire frame")
	}
}
