package esp3_test

import (
	"bytes"
	"testing"

	"github.com/yusufcanb/esp3"
)

func FuzzTelegram(f *testing.F) {
	for _, v := range vectors[packetVector](f, "packets") {
		f.Add(byte(v.Type), unhex(f, v.Data), unhex(f, v.Optional))
	}
	f.Add(byte(1), []byte{0xd4}, []byte{})
	f.Add(byte(1), []byte{0xd5, 0, 1, 2, 3, 4, 0}, []byte{1, 2})
	f.Add(byte(1), []byte{0xa6, 0xd5, 0, 1, 2, 3, 4, 0}, []byte{3, 5, 6, 7, 8})
	f.Fuzz(func(t *testing.T, typ byte, data, opt []byte) {
		p := esp3.Packet{Type: esp3.PacketType(typ), Data: data, Optional: opt}
		if r, err := p.Response(); err == nil {
			if p.Type != esp3.TypeResponse || byte(r.Code) != data[0] || !bytes.Equal(r.Data, data[1:]) || !bytes.Equal(r.Optional, opt) {
				t.Fatal("response mismatch")
			}
		}
		if e, err := p.Event(); err == nil {
			if p.Type != esp3.TypeEvent || byte(e.Code) != data[0] || !bytes.Equal(e.Data, data[1:]) || !bytes.Equal(e.Optional, opt) {
				t.Fatal("event mismatch")
			}
		}
		r, err := p.Radio()
		if err != nil {
			return
		}
		if p.Type != esp3.TypeRadioERP1 {
			t.Fatal("wrong packet type")
		}
		out, err := esp3.NewRadioPacket(r.RORG, r.Payload, r.Sender, r.Destination, r.Status)
		if err != nil || !bytes.Equal(out.Data, p.Data) {
			t.Fatalf("ERP1 data did not round-trip: %v", err)
		}
		r.Learn()
		r.TeachInProfile()
		query, err := r.UTE()
		if err != nil {
			return
		}
		reply, err := r.UTEResponse(0x01020304, esp3.UTERejected)
		if query.IsResponse || !query.ResponseExpected {
			if err != esp3.ErrNoUTEReply {
				t.Fatal("unexpected reply")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		response, err := reply.Radio()
		if err != nil || response.Destination == esp3.Broadcast || response.Destination != r.Sender {
			t.Fatalf("bad response address: %v", err)
		}
		u, err := response.UTE()
		if err != nil || !u.IsResponse || u.Profile != query.Profile || u.Channel != query.Channel || u.Result != esp3.UTERejected {
			t.Fatalf("invalid reply: %+v, %v", u, err)
		}
	})
}
