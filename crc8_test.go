package esp3

import "testing"

func TestCRC8(t *testing.T) {
	for _, tc := range []struct {
		input []byte
		want  byte
	}{
		{nil, 0},
		{[]byte("123456789"), 0xf4},
		{[]byte{0, 1, 0, 5}, 0x70}, // CO_RD_IDBASE header
		{[]byte{8}, 0x38},          // CO_RD_IDBASE data
	} {
		if got := crc8(tc.input); got != tc.want {
			t.Errorf("crc8(%x) = %02x, want %02x", tc.input, got, tc.want)
		}
	}
}
