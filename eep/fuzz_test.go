package eep_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/yusufcanb/esp3"
	"github.com/yusufcanb/esp3/eep"
)

func FuzzDecodeProfile(f *testing.F) {
	cases := vectors[vector](f, "profiles")
	profiles := make([]eep.Profile, len(cases))
	formats := make([]esp3.RORG, len(cases))
	for i, tc := range cases {
		profiles[i] = profile(f, tc.EEP)
		r := radio(f, tc.Frame)
		formats[i] = r.RORG
		f.Add(byte(i), r.Payload, r.Status)
	}
	f.Fuzz(func(t *testing.T, index byte, data []byte, status byte) {
		i := int(index) % len(cases)
		tc := cases[i]
		p := profiles[i]
		r := esp3.Radio{RORG: formats[i], Payload: data, Status: status}
		before := bytes.Clone(data)
		values, err := p.DecodeWith(r, tc.Selector)
		if !bytes.Equal(data, before) {
			t.Fatal("payload modified")
		}
		if err != nil {
			if values != nil {
				t.Fatal("partial result on error")
			}
			return
		}
		if len(values) != len(tc.Fields) {
			t.Fatal("unexpected layout")
		}
		for j, value := range values {
			if value.Shortcut != tc.Fields[j].Shortcut || reflect.TypeOf(value.Value) != reflect.TypeOf(tc.Fields[j].Value) {
				t.Fatalf("field %d changed shortcut or type", j)
			}
		}
		// A selector inferred from a valid command must use the same layout.
		automatic, err := p.DecodeWith(r, eep.Selector{Direction: tc.Direction})
		if err != nil || !reflect.DeepEqual(values, automatic) {
			t.Fatalf("automatic selection mismatch: %v", err)
		}
	})
}
