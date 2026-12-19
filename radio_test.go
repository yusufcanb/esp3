package esp3_test

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/yusufcanb/esp3"
)

func TestDeviceIDs(t *testing.T) {
	for _, s := range []string{"00:01:aB:CD", "0001abcd"} {
		got, err := esp3.ParseID(s)
		if err != nil || got != 0x0001abcd || got.String() != "00:01:AB:CD" {
			t.Fatalf("ID %q: %v, %v", s, got, err)
		}
	}
	for _, s := range []string{"", "1", "01:2:03:04", "01-02-03-04", "GG:02:03:04", "12:34567", "0011223344"} {
		if _, err := esp3.ParseID(s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
}

func TestProfileTelegramTypes(t *testing.T) {
	for _, tc := range vectors[packetVector](t, "profiles") {
		p := parseFrame(t, tc.Frame)
		r, err := p.Radio()
		if err != nil || fmt.Sprintf("%02X", r.RORG) != tc.EEP[:2] {
			t.Fatalf("%s: RORG %02X, error %v", tc.EEP, r.RORG, err)
		}
	}
}

func TestTransmitVectors(t *testing.T) {
	type transmitVector struct {
		packetVector
		Sender, Destination string
		Learn               bool
	}
	for _, tc := range vectors[transmitVector](t, "transmit") {
		t.Run(tc.Name, func(t *testing.T) {
			p := parseFrame(t, tc.Frame)
			r, err := p.Radio()
			if err != nil {
				t.Fatal(err)
			}
			if tc.EEP != "" {
				if r.Sender.String() != tc.Sender || r.Destination.String() != tc.Destination {
					t.Fatalf("unexpected addresses %s -> %s", r.Sender, r.Destination)
				}
				if (r.RORG == esp3.RORG1BS || r.RORG == esp3.RORG4BS) && r.Learn() != tc.Learn {
					t.Fatalf("learn = %t, want %t", r.Learn(), tc.Learn)
				}
			}
			if _, ok := r.DBm(); ok {
				t.Fatal("transmit marker interpreted as measured RSSI")
			}
			if len(p.Optional) == 0 {
				if r.Destination != esp3.Broadcast {
					t.Fatal("missing broadcast default")
				}
				return
			}
			tx, err := esp3.NewRadioPacket(r.RORG, r.Payload, r.Sender, r.Destination, r.Status)
			if err != nil {
				t.Fatal(err)
			}
			r.Payload[0] ^= 0xff
			if got := marshal(t, tx); !bytes.Equal(got, unhex(t, tc.Frame)) {
				t.Fatalf("transmit %x, want %s", got, tc.Frame)
			}
		})
	}
}

func TestRadioLengths(t *testing.T) {
	for _, tc := range []struct {
		rorg     esp3.RORG
		min, max int
	}{
		{esp3.RORGRPS, 1, 1}, {esp3.RORG1BS, 1, 1}, {esp3.RORG4BS, 4, 4},
		{esp3.RORGVLD, 1, 14}, {esp3.RORGUTE, 7, 7}, {0xee, 1, 14},
	} {
		for n := 0; n <= 15; n++ {
			payload := bytes.Repeat([]byte{0x55}, n)
			p := esp3.Packet{Type: esp3.TypeRadioERP1, Data: append([]byte{byte(tc.rorg)}, payload...)}
			p.Data = append(p.Data, 1, 2, 3, 4, 0x32)
			r, rxErr := p.Radio()
			_, txErr := esp3.NewRadioPacket(tc.rorg, payload, 0x01020304, esp3.Broadcast, 0x32)
			if n < tc.min || n > tc.max {
				if !errors.Is(rxErr, esp3.ErrInvalidData) || !errors.Is(txErr, esp3.ErrInvalidData) {
					t.Errorf("RORG %02x length %d: rx %v tx %v", tc.rorg, n, rxErr, txErr)
				}
				continue
			}
			if rxErr != nil || txErr != nil || r.RORG != tc.rorg || r.Sender != 0x01020304 || r.Status != 0x32 ||
				!bytes.Equal(r.Payload, payload) || cap(r.Payload) != n {
				t.Fatalf("RORG %02x length %d: %+v, rx %v tx %v", tc.rorg, n, r, rxErr, txErr)
			}
		}
	}
}

func TestAddressedRadioLengths(t *testing.T) {
	for _, tc := range []struct {
		rorg    esp3.RORG
		payload string
		valid   bool
	}{
		{esp3.RORGVLD, "010203040506070809", true},
		{esp3.RORGVLD, "0102030405060708090A", false},
		{0xd1, "0102030405060708090A", false},
		// In an explicit ADT, the first byte is the embedded RORG.
		{esp3.RORGADT, "", false},
		{esp3.RORGADT, "D2", false},
		{esp3.RORGADT, "D501", true},
		{esp3.RORGADT, "D50102", false},
		{esp3.RORGADT, "A5010203", false},
		{esp3.RORGADT, "A6D201", false},
		{esp3.RORGADT, "D2010203040506070809", true},
		{esp3.RORGADT, "D20102030405060708090A", false},
	} {
		payload := unhex(t, tc.payload)
		p := esp3.Packet{
			Type:     esp3.TypeRadioERP1,
			Data:     append([]byte{byte(tc.rorg)}, payload...),
			Optional: unhex(t, "0311223344FF00"),
		}
		p.Data = append(p.Data, 1, 2, 3, 4, 0)
		r, rxErr := p.Radio()
		out, txErr := esp3.NewRadioPacket(tc.rorg, payload, 0x01020304, 0x11223344, 0)
		if !tc.valid {
			if !errors.Is(rxErr, esp3.ErrInvalidData) || !errors.Is(txErr, esp3.ErrInvalidData) {
				t.Errorf("accepted addressed %x: rx %v tx %v", p.Data, rxErr, txErr)
			}
			continue
		}
		if rxErr != nil || txErr != nil || !bytes.Equal(r.Payload, payload) ||
			!bytes.Equal(out.Data, p.Data) || !bytes.Equal(out.Optional, p.Optional) {
			t.Errorf("addressed %x: radio %+v, packet %+v, rx %v tx %v", p.Data, r, out, rxErr, txErr)
		}
	}
}

func TestADTRequiresDestination(t *testing.T) {
	p := esp3.Packet{Type: esp3.TypeRadioERP1, Data: unhex(t, "A6D2010102030400")}
	for _, opt := range [][]byte{nil, {3}, unhex(t, "03FFFFFFFFFF00")} {
		p.Optional = opt
		if _, err := p.Radio(); !errors.Is(err, esp3.ErrInvalidData) {
			t.Errorf("accepted ADT without destination, optional %x: %v", opt, err)
		}
	}
	if _, err := esp3.NewRadioPacket(esp3.RORGADT, []byte{0xd2, 1}, 1, esp3.Broadcast, 0); !errors.Is(err, esp3.ErrInvalidData) {
		t.Errorf("built ADT with broadcast destination: %v", err)
	}
}

func TestBroadcastSender(t *testing.T) {
	p := esp3.Packet{Type: esp3.TypeRadioERP1, Data: unhex(t, "D555FFFFFFFF00")}
	if _, err := p.Radio(); !errors.Is(err, esp3.ErrInvalidData) {
		t.Errorf("received broadcast sender: %v", err)
	}
	if _, err := esp3.NewRadioPacket(esp3.RORG1BS, []byte{0x55}, esp3.Broadcast, 1, 0); !errors.Is(err, esp3.ErrInvalidData) {
		t.Errorf("built packet with broadcast sender: %v", err)
	}
}

func TestOptionalFields(t *testing.T) {
	opt := []byte{2, 0x12, 0x34, 0x56, 0x78, 68, 4, 0xab}
	for n := 0; n <= len(opt); n++ {
		p := esp3.Packet{Type: esp3.TypeRadioERP1, Data: unhex(t, "D2550102030431"), Optional: opt[:n]}
		r, err := p.Radio()
		if n >= 2 && n <= 4 {
			if !errors.Is(err, esp3.ErrInvalidData) {
				t.Fatalf("accepted partial destination at %d", n)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		want := esp3.Radio{RORG: esp3.RORGVLD, Sender: 0x01020304, Destination: esp3.Broadcast, Status: 0x31, RSSI: 0xff}
		if n >= 1 {
			want.SubTelNum = 2
		}
		if n >= 5 {
			want.Destination = 0x12345678
		}
		if n >= 6 {
			want.RSSI = 68
		}
		if n >= 7 {
			want.SecurityLevel = 4
		}
		dbm, ok := r.DBm()
		if r.Destination != want.Destination || r.SubTelNum != want.SubTelNum || r.SecurityLevel != want.SecurityLevel ||
			r.RSSI != want.RSSI || ok != (n >= 6) || (ok && dbm != -68) || r.Status != want.Status {
			t.Fatalf("optional length %d: got %+v, signal %d/%t", n, r, dbm, ok)
		}
		if hops, valid := r.RepeaterCount(); !valid || hops != 1 {
			t.Fatal("status read from optional data")
		}
	}
}

func TestRepeaterCount(t *testing.T) {
	for _, tc := range []struct {
		status, hops byte
		valid        bool
	}{
		{0x30, 0, true}, {0x81, 1, true}, {0x22, 2, true}, {0x0f, 0, true}, {0x03, 3, false},
	} {
		r := esp3.Radio{Status: tc.status}
		if n, valid := r.RepeaterCount(); n != tc.hops || valid != tc.valid {
			t.Errorf("status %02x: count %d valid %v", tc.status, n, valid)
		}
	}
}

func ExamplePacket_Radio() {
	p := esp3.Packet{Type: esp3.TypeRadioERP1,
		Data:     []byte{0xd5, 0x09, 1, 2, 3, 4, 0},
		Optional: []byte{1, 0xff, 0xff, 0xff, 0xff, 54, 0},
	}
	r, err := p.Radio()
	if err != nil {
		fmt.Println(err)
		return
	}
	if dbm, ok := r.DBm(); ok {
		fmt.Printf("%s, %d dBm, payload %X\n", r.Sender, dbm, r.Payload)
	}
	// Output: 01:02:03:04, -54 dBm, payload 09
}
