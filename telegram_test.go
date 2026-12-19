package esp3_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/yusufcanb/esp3"
)

func parseFrame(t *testing.T, wire string) esp3.Packet {
	t.Helper()
	p, rest, err := esp3.Parse(unhex(t, wire))
	if err != nil || len(rest) != 0 {
		t.Fatalf("frame: remaining %x, error %v", rest, err)
	}
	return p
}

type radioVector struct {
	RORG                esp3.RORG
	Sender, Destination string
	DBm                 int
	Status, Repeaters   byte
	Learn               bool
	ContainsEEP         bool `json:"contains_eep"`
	Func, Type          byte
	Manufacturer        uint16
}

type uteVector struct {
	Bidirectional    bool
	ResponseExpected bool            `json:"response_expected"`
	RequestType      esp3.UTERequest `json:"request_type"`
	Channel          byte
	EEPRORG          esp3.RORG `json:"eep_rorg"`
	Sender, Reply    string
}

type codeVector struct {
	Code byte
	Data string
}

type telegramVector struct {
	packetVector
	Radio           *radioVector
	UTE             *uteVector
	Response, Event *codeVector
}

func TestTelegramVectors(t *testing.T) {
	for _, tc := range vectors[telegramVector](t, "packets") {
		t.Run(tc.Name, func(t *testing.T) {
			p := parseFrame(t, tc.Frame)
			switch p.Type {
			case esp3.TypeRadioERP1:
				if tc.Radio == nil {
					t.Fatal("missing radio expectations")
				}
				r, err := p.Radio()
				if err != nil {
					t.Fatal(err)
				}
				dbm, ok := r.DBm()
				if !ok {
					t.Fatal("missing signal strength")
				}
				hops, ok := r.RepeaterCount()
				if !ok {
					t.Fatal("invalid repeater count")
				}
				profile, hasEEP := r.TeachInProfile()
				got := radioVector{
					RORG: r.RORG, Sender: r.Sender.String(), Destination: r.Destination.String(),
					DBm: dbm, Status: r.Status, Repeaters: hops, Learn: r.Learn(), ContainsEEP: hasEEP,
					Func: profile.Func, Type: profile.Type, Manufacturer: profile.Manufacturer,
				}
				if got != *tc.Radio {
					t.Fatalf("radio: got %+v, want %+v", got, *tc.Radio)
				}
				if r.RORG == esp3.RORGUTE {
					checkUTEVector(t, r, tc.UTE)
				}
			case esp3.TypeResponse:
				r, err := p.Response()
				if err != nil {
					t.Fatal(err)
				}
				checkCode(t, byte(r.Code), r.Data, r.Optional, tc.Response, tc.Optional)
			case esp3.TypeEvent:
				e, err := p.Event()
				if err != nil {
					t.Fatal(err)
				}
				checkCode(t, byte(e.Code), e.Data, e.Optional, tc.Event, tc.Optional)
			}
			if !bytes.Equal(marshal(t, p), unhex(t, tc.Frame)) {
				t.Fatal("view changed the original frame")
			}
		})
	}
}

func checkCode(t *testing.T, code byte, data, optional []byte, want *codeVector, opt string) {
	t.Helper()
	if want == nil || code != want.Code || !bytes.Equal(data, unhex(t, want.Data)) || !bytes.Equal(optional, unhex(t, opt)) {
		t.Fatalf("unexpected code %02x, data %x, optional %x", code, data, optional)
	}
}

func checkUTEVector(t *testing.T, r esp3.Radio, want *uteVector) {
	t.Helper()
	if want == nil {
		t.Fatal("missing UTE expectations")
	}
	u, err := r.UTE()
	if err != nil {
		t.Fatal(err)
	}
	if u.IsResponse || u.Bidirectional != want.Bidirectional || u.ResponseExpected != want.ResponseExpected ||
		u.Request != want.RequestType || u.Channel != want.Channel || u.Profile.RORG != want.EEPRORG {
		t.Fatalf("unexpected UTE: %+v", u)
	}
	sender, err := esp3.ParseID(want.Sender)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := r.UTEResponse(sender, esp3.UTETeachInAccepted)
	if err != nil {
		t.Fatal(err)
	}
	if got := marshal(t, reply); !bytes.Equal(got, unhex(t, want.Reply)) {
		t.Fatalf("UTE reply %x, want %s", got, want.Reply)
	}
}

func TestTypedErrors(t *testing.T) {
	wrong := esp3.Packet{Type: esp3.TypeRadioERP2, Data: []byte{1}}
	if _, err := wrong.Radio(); !errors.Is(err, esp3.ErrPacketType) {
		t.Fatal(err)
	}
	if _, err := wrong.Response(); !errors.Is(err, esp3.ErrPacketType) {
		t.Fatal(err)
	}
	if _, err := wrong.Event(); !errors.Is(err, esp3.ErrPacketType) {
		t.Fatal(err)
	}
	p := esp3.Packet{Type: esp3.TypeResponse, Optional: []byte{1}}
	if _, err := p.Response(); !errors.Is(err, esp3.ErrInvalidData) {
		t.Fatal(err)
	}
	p.Type = esp3.TypeEvent
	if _, err := p.Event(); !errors.Is(err, esp3.ErrInvalidData) {
		t.Fatal(err)
	}
}

func TestControllerCodes(t *testing.T) {
	// Keep non-success and future codes, plus arbitrary controller data.
	for _, code := range []byte{0x01, 0x04, 0x07, 0xfe} {
		p := esp3.Packet{Type: esp3.TypeResponse, Data: []byte{code, 0x55, 2}, Optional: []byte{3}}
		r, err := p.Response()
		if err != nil {
			t.Fatal(err)
		}
		want := &codeVector{code, "5502"}
		checkCode(t, byte(r.Code), r.Data, r.Optional, want, "03")
		p.Type = esp3.TypeEvent
		event, err := p.Event()
		if err != nil {
			t.Fatal(err)
		}
		checkCode(t, byte(event.Code), event.Data, event.Optional, want, "03")
	}
}
