package esp3_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/yusufcanb/esp3"
)

func TestLearn(t *testing.T) {
	for _, tc := range []struct {
		rorg           esp3.RORG
		payload        string
		learn, profile bool
	}{
		{esp3.RORG1BS, "00", true, false},
		{esp3.RORG1BS, "08", false, false},
		{esp3.RORG4BS, "00000000", true, false},
		{esp3.RORG4BS, "00000088", false, false},
		{esp3.RORG4BS, "AAADBC80", true, true},
		{esp3.RORGRPS, "00", true, false},
		{esp3.RORGVLD, "00", true, false},
		{0xee, "00", false, false},
		{esp3.RORG4BS, "", false, false},
		{esp3.RORG1BS, "", false, false},
	} {
		r := esp3.Radio{RORG: tc.rorg, Payload: unhex(t, tc.payload)}
		profile, ok := r.TeachInProfile()
		if r.Learn() != tc.learn || ok != tc.profile {
			t.Errorf("%02X %x: learn=%t, has profile=%t", tc.rorg, r.Payload, r.Learn(), ok)
		}
		if ok && profile != (esp3.TeachInProfile{RORG: esp3.RORG4BS, Func: 0x2a, Type: 0x55, Manufacturer: 0x5bc}) {
			t.Errorf("4BS profile = %+v", profile)
		}
	}
}

func TestUTEQueriesAndReplies(t *testing.T) {
	for _, tc := range []struct {
		query   byte
		request esp3.UTERequest
		result  esp3.UTEResult
		reply   byte
	}{
		{0x00, esp3.UTETeachIn, esp3.UTETeachInAccepted, 0x11},
		{0x80, esp3.UTETeachIn, esp3.UTERejected, 0x81},
		{0x90, esp3.UTEDelete, esp3.UTEDeleteAccepted, 0xa1},
		{0x20, esp3.UTEUnspecified, esp3.UTEUnsupportedEEP, 0x31},
		{0xa0, esp3.UTEUnspecified, esp3.UTEDeleteAccepted, 0xa1},
	} {
		payload := []byte{tc.query, 3, 0xbc, 5, 0x41, 0x14, 0xd2}
		query := esp3.Radio{RORG: esp3.RORGUTE, Sender: 0x01020304, Payload: payload}
		u, err := query.UTE()
		profile := esp3.TeachInProfile{RORG: esp3.RORGVLD, Func: 0x14, Type: 0x41, Manufacturer: 0x5bc}
		if err != nil || u.IsResponse || u.Bidirectional != (tc.query&0x80 != 0) || !u.ResponseExpected || u.Channel != 3 ||
			u.Request != tc.request || u.Profile != profile || query.Learn() != (tc.request != esp3.UTEDelete) {
			t.Fatalf("query %02x: %+v, %v", tc.query, u, err)
		}
		p, err := query.UTEResponse(0x10203040, tc.result)
		if err != nil {
			t.Fatal(err)
		}
		if payload[0] != tc.query || p.Data[1] != tc.reply || !bytes.Equal(p.Data[2:8], payload[1:]) {
			t.Fatalf("query %x, reply %x", payload, p.Data)
		}
		r, err := p.Radio()
		if err != nil || r.RORG != esp3.RORGUTE || r.Sender != 0x10203040 || r.Destination != query.Sender || r.Learn() {
			t.Fatalf("reply radio %+v, %v", r, err)
		}
		reply, err := r.UTE()
		if err != nil || !reply.IsResponse || reply.ResponseExpected || reply.Channel != u.Channel || reply.Profile != profile ||
			reply.Result != tc.result || reply.Bidirectional != u.Bidirectional {
			t.Fatalf("reply %+v, %v", reply, err)
		}
		if _, err := r.UTEResponse(1, esp3.UTERejected); !errors.Is(err, esp3.ErrNoUTEReply) {
			t.Fatalf("allowed reply to response: %v", err)
		}
	}
}

func TestUTEBroadcastSender(t *testing.T) {
	for _, tc := range []struct{ query, reply esp3.ID }{
		{esp3.Broadcast, 0x11223344},
		{0x01020304, esp3.Broadcast},
	} {
		r := esp3.Radio{RORG: esp3.RORGUTE, Sender: tc.query, Payload: unhex(t, "A0FF3E000101D2")}
		p, err := r.UTEResponse(tc.reply, esp3.UTETeachInAccepted)
		if !errors.Is(err, esp3.ErrInvalidData) || len(p.Data) != 0 {
			t.Errorf("reply from %s to %s: %+v, %v", tc.reply, tc.query, p, err)
		}
	}
}

func TestUTEInvalidRequests(t *testing.T) {
	for _, tc := range []struct {
		name    string
		rorg    esp3.RORG
		payload string
		result  esp3.UTEResult
		want    error
	}{
		{"wrong RORG", esp3.RORGVLD, "80000000000000", 0, esp3.ErrPacketType},
		{"truncated", esp3.RORGUTE, "80", 0, esp3.ErrInvalidData},
		{"overlong", esp3.RORGUTE, "8000000000000000", 0, esp3.ErrInvalidData},
		{"reserved manufacturer bits", esp3.RORGUTE, "80000008000000", 0, esp3.ErrInvalidData},
		{"reserved command", esp3.RORGUTE, "82000000000000", 0, esp3.ErrInvalidData},
		{"reserved request", esp3.RORGUTE, "B0000000000000", 0, esp3.ErrInvalidData},
		{"reserved response bit", esp3.RORGUTE, "C1000000000000", 0, esp3.ErrInvalidData},
		{"no response requested", esp3.RORGUTE, "C0000000000000", 0, esp3.ErrNoUTEReply},
		{"invalid result", esp3.RORGUTE, "A0000000000000", 4, esp3.ErrInvalidData},
		{"delete during teach-in", esp3.RORGUTE, "80000000000000", esp3.UTEDeleteAccepted, esp3.ErrInvalidData},
		{"teach-in during delete", esp3.RORGUTE, "90000000000000", esp3.UTETeachInAccepted, esp3.ErrInvalidData},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := esp3.Radio{RORG: tc.rorg, Payload: unhex(t, tc.payload)}
			if packet, err := r.UTEResponse(1, tc.result); !errors.Is(err, tc.want) || len(packet.Data) != 0 {
				t.Fatalf("got %+v and %v, want %v", packet, err, tc.want)
			}
		})
	}
}
