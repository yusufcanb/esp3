package esp3_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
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
		{"missing checksum", "55000100057008", esp3.ErrDataCRC},
		{"empty header", "55000000051b", esp3.ErrEmptyPacket},
		{"empty frame", "55000000051b00", esp3.ErrEmptyPacket},
		{"empty header CRC doubles as sync", "55000000c5", esp3.ErrEmptyPacket},
		{"check CRC before empty lengths", "55000000051c", esp3.ErrHeaderCRC},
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

func TestEmptyFrameWithSyncInType(t *testing.T) {
	// The empty frame has a valid header CRC. Starting at the type byte
	// instead would form another valid header declaring 44,032 data bytes.
	next := esp3.Packet{Type: 0x7f, Data: make([]byte, 90)}
	wire := marshal(t, next)
	input := append(unhex(t, "5500000055ac00"), wire...)
	_, rest, err := esp3.Parse(input)
	if err != esp3.ErrEmptyPacket || !bytes.Equal(rest, wire) {
		t.Errorf("Parse: %v, %d bytes remaining, want %d", err, len(rest), len(wire))
	}
	d := esp3.NewDecoder(bytes.NewReader(input))
	if _, err := d.Decode(); err != esp3.ErrEmptyPacket {
		t.Fatalf("expected empty packet error, got %v", err)
	}
	got, err := d.Decode()
	if err != nil {
		t.Fatal(err)
	}
	checkPacket(t, got, next)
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

func TestSyncAsChecksum(t *testing.T) {
	event := unhex(t, "5500010004770107")
	for _, tc := range []struct {
		name, frame string
		want        error
	}{
		{"valid checksum", "550001007f11c555", nil},
		{"corrupt checksum resembles sync", "5500010005700855", esp3.ErrDataCRC},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := unhex(t, tc.frame)
			wire := append(first, event...)
			d := esp3.NewDecoder(iotest.OneByteReader(bytes.NewReader(wire)))
			p, rest, err := esp3.Parse(wire)
			got, streamErr := d.Decode()
			if err != tc.want || streamErr != tc.want {
				t.Fatalf("Parse: %v, Decode: %v, want %v", err, streamErr, tc.want)
			}
			checkPacket(t, got, p)
			if tc.want == nil {
				if !bytes.Equal(marshal(t, p), first) {
					t.Fatal("valid checksum not consumed")
				}
			} else {
				// The bad checksum is a candidate sync, followed by a real sync.
				_, rest, err = esp3.Parse(rest)
				_, streamErr = d.Decode()
				if err != esp3.ErrHeaderCRC || streamErr != esp3.ErrHeaderCRC {
					t.Fatalf("false sync: Parse: %v, Decode: %v", err, streamErr)
				}
			}
			if !bytes.Equal(rest, event) {
				t.Fatalf("remaining %x, want %x", rest, event)
			}
			got, err = d.Decode()
			if err != nil || !bytes.Equal(marshal(t, got), event) {
				t.Fatalf("event: %+v, %v", got, err)
			}
		})
	}
}

// interruptReader models a deadline or a device that repeatedly returns no data.
type interruptReader struct {
	emptyReads int
	next       io.Reader
}

func (r *interruptReader) Read(b []byte) (int, error) {
	if r.emptyReads > 0 {
		r.emptyReads--
		return 0, nil
	}
	if r.emptyReads == 0 {
		r.emptyReads--
		return 0, os.ErrDeadlineExceeded
	}
	return r.next.Read(b)
}

func TestDecoderResumeAfterDeadline(t *testing.T) {
	frame := unhex(t, "5500050102DB00FF9E55000A79")
	for i := 0; i < len(frame); i++ {
		r := io.MultiReader(bytes.NewReader(frame[:i]), &interruptReader{next: bytes.NewReader(frame[i:])})
		d := esp3.NewDecoder(r)
		if _, err := d.Decode(); err != os.ErrDeadlineExceeded {
			t.Fatalf("split %d: %v", i, err)
		}
		got, err := d.Decode()
		if err != nil || !bytes.Equal(marshal(t, got), frame) {
			t.Fatalf("split %d: %+v, %v", i, got, err)
		}
	}
}

func TestDecoderNoProgress(t *testing.T) {
	// Supply a valid header and stall during the body. A finite fallback
	// deadline keeps this test from hanging if the retry bound regresses.
	r := io.MultiReader(bytes.NewReader(unhex(t, "550001000570")), &interruptReader{emptyReads: 10000})
	if _, err := esp3.NewDecoder(r).Decode(); err != io.ErrNoProgress {
		t.Fatalf("stalled body: got %v", err)
	}
}
