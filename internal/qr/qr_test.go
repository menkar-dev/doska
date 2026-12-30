package qr

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
)

// The examples of ISO/IEC 18004 (01234567, 1-M) and of the thonky.com tutorial (HELLO WORLD, 1-M).
func TestErrorCorrectionVectors(t *testing.T) {
	for _, v := range []struct{ data, ec []byte }{
		{[]byte{0x10, 0x20, 0x0C, 0x56, 0x61, 0x80, 0xEC, 0x11, 0xEC, 0x11, 0xEC, 0x11, 0xEC, 0x11, 0xEC, 0x11},
			[]byte{0xA5, 0x24, 0xD4, 0xC1, 0xED, 0x36, 0xC7, 0x87, 0x2C, 0x55}},
		{[]byte{32, 91, 11, 120, 209, 114, 220, 77, 67, 64, 236, 17, 236, 17, 236, 17},
			[]byte{196, 35, 39, 119, 235, 215, 231, 226, 93, 23}},
	} {
		if got := errorCorrection(v.data, len(v.ec)); !bytes.Equal(got, v.ec) {
			t.Errorf("% x: got % x, want % x", v.data, got, v.ec)
		}
	}
}

// Format and version information as tabulated in the standard.
func TestInformationWords(t *testing.T) {
	for mask, want := range []int{0b101010000010010, 0b101000100100101, 0b101111001111100, 0b101101101001011,
		0b100010111111001, 0b100000011001110, 0b100111110010111, 0b100101010100000} {
		if got := formatWord(mask); got != want {
			t.Errorf("format of mask %d: %015b, want %015b", mask, got, want)
		}
	}
	for n, want := range map[int]int{7: 0b000111110010010100, 8: 0b001000010110111100, 9: 0b001001101010011001, 10: 0b001010010011010011} {
		if got := versionWord(n); got != want {
			t.Errorf("version %d: %018b, want %018b", n, got, want)
		}
	}
}

func picture(c *Code) string {
	var b strings.Builder
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if c.Dark(x, y) {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// The whole pictures, pinned after a third-party decoder (OpenCV) read them back.
func TestPictures(t *testing.T) {
	for _, v := range []struct {
		text string
		size int
		sum  string
	}{
		{"otpauth://totp/Doska:anna?secret=JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP&issuer=Doska", 37, "59b0a5a54acabd37763632dfbac1181c4970a0828b7b5520c03ab2a64f0ed706"},
		{strings.Repeat("doska ", 30), 53, "d18356883b45abc8169a8c663391faeb7aaaac320ceeddbb09205cf819b0c6a6"},
	} {
		c, err := Encode(v.text)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(picture(c)))
		if c.Size != v.size || hex.EncodeToString(sum[:]) != v.sum {
			t.Errorf("%q: size %d, sum %x", v.text, c.Size, sum)
		}
	}
	if _, err := Encode(strings.Repeat("x", 214)); err != ErrTooLong {
		t.Errorf("214 bytes: %v", err)
	}
}
