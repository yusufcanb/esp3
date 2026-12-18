package esp3_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/iotest"

	"github.com/yusufcanb/esp3"
)

type streamVector struct {
	Name, Input, Result, Remaining, Frame string
}

func TestReferenceStreams(t *testing.T) {
	for _, tc := range vectors[streamVector](t, "streams") {
		t.Run(tc.Name, func(t *testing.T) {
			input := unhex(t, tc.Input)
			p, rest, err := esp3.Parse(input)
			if !bytes.Equal(rest, unhex(t, tc.Remaining)) {
				t.Fatalf("remaining %x, want %s", rest, tc.Remaining)
			}
			switch tc.Result {
			case "OK":
				if err != nil || !bytes.Equal(marshal(t, p), unhex(t, tc.Frame)) {
					t.Fatalf("expected frame %s, got %+v and %v", tc.Frame, p, err)
				}
			case "INCOMPLETE":
				want := io.ErrUnexpectedEOF
				if tc.Remaining == "" {
					want = io.EOF
				}
				if err != want {
					t.Fatalf("got %v, want %v", err, want)
				}
			case "CRC_MISMATCH":
				if err != esp3.ErrHeaderCRC && err != esp3.ErrDataCRC {
					t.Fatalf("expected CRC failure, got %v", err)
				}
			default:
				t.Fatalf("unknown result %q", tc.Result)
			}
			d := esp3.NewDecoder(iotest.OneByteReader(bytes.NewReader(input)))
			got, decodeErr := d.Decode()
			if decodeErr != err {
				t.Fatalf("Decode: %v, Parse: %v", decodeErr, err)
			}
			checkPacket(t, got, p)
			if err == nil || tc.Result == "CRC_MISMATCH" {
				next, _, wantErr := esp3.Parse(rest)
				got, gotErr := d.Decode()
				if gotErr != wantErr {
					t.Fatalf("next Decode: %v, want %v", gotErr, wantErr)
				}
				checkPacket(t, got, next)
			}
		})
	}
}

func TestEverySplit(t *testing.T) {
	for _, tc := range vectors[packetVector](t, "packets") {
		t.Run(tc.Name, func(t *testing.T) {
			frame := unhex(t, tc.Frame)
			for i := 1; i < len(frame); i++ {
				_, rest, err := esp3.Parse(frame[:i])
				if err != io.ErrUnexpectedEOF || !bytes.Equal(rest, frame[:i]) {
					t.Fatalf("split %d: remaining %x, error %v", i, rest, err)
				}
				r := io.MultiReader(bytes.NewReader(frame[:i]), bytes.NewReader(frame[i:]))
				p, err := esp3.NewDecoder(r).Decode()
				if err != nil || !bytes.Equal(marshal(t, p), frame) {
					t.Fatalf("split %d: packet %+v, error %v", i, p, err)
				}
			}
		})
	}
}

func TestDecoderRecovery(t *testing.T) {
	good := unhex(t, "5500010005700838")
	for _, tc := range []struct {
		name   string
		prefix string
		want   error
	}{
		{"false sync before header", "55", esp3.ErrHeaderCRC},
		{"corrupt length", "55ffffff0100", esp3.ErrHeaderCRC},
		{"bad data with sync", "5500010005705500", esp3.ErrDataCRC},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := append(unhex(t, tc.prefix), good...)
			if _, rest, err := esp3.Parse(input); err != tc.want || !bytes.Equal(rest, good) {
				t.Fatalf("Parse: %v, remaining %x", err, rest)
			}
			d := esp3.NewDecoder(bytes.NewReader(input))
			if _, err := d.Decode(); err != tc.want {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
			p, err := d.Decode()
			if err != nil || !bytes.Equal(marshal(t, p), good) {
				t.Fatalf("could not recover next frame: %+v, %v", p, err)
			}
		})
	}
}

func TestDecoderReadErrors(t *testing.T) {
	frame := unhex(t, "5500010005700838")
	stop := errors.New("reader disconnected")
	for i := 0; i < len(frame); i++ {
		r := io.MultiReader(bytes.NewReader(frame[:i]), iotest.ErrReader(stop))
		if _, err := esp3.NewDecoder(r).Decode(); !errors.Is(err, stop) {
			t.Fatalf("after %d bytes: got %v, want reader error", i, err)
		}
	}
}

func TestDecoderPacketLifetime(t *testing.T) {
	frame := unhex(t, "5500050102DB00FF9E55000A79")
	// Force a buffer refill, then return the last bytes together with EOF.
	stream := append(bytes.Clone(frame), make([]byte, 8192)...)
	stream = append(stream, frame...)
	d := esp3.NewDecoder(iotest.DataErrReader(bytes.NewReader(stream)))
	first, err := d.Decode()
	if err != nil {
		t.Fatal(err)
	}
	second, err := d.Decode()
	if err != nil {
		t.Fatal(err)
	}
	second.Data[0]++
	second.Optional[0]++
	if !bytes.Equal(marshal(t, first), frame) {
		t.Fatal("previous packet overwritten")
	}
	if _, err := d.Decode(); err != io.EOF {
		t.Fatalf("expected EOF, got %v", err)
	}
}

func ExampleDecoder_Decode() {
	wire := []byte{0x55, 0x00, 0x01, 0x00, 0x05, 0x70, 0x08, 0x38}
	decoder := esp3.NewDecoder(bytes.NewReader(wire))
	packet, err := decoder.Decode()
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Printf("type %02X, data %X\n", packet.Type, packet.Data)
	// Output: type 05, data 08
}
