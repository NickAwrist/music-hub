package qr

import (
	"bytes"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/NickAwrist/music-hub/internal/fault"
)

// The published worked example for "HELLO WORLD" at version 1-M.
func TestReedSolomon(t *testing.T) {
	data := []byte{32, 91, 11, 120, 209, 114, 220, 77, 67, 64, 236, 17, 236, 17, 236, 17}
	want := []byte{196, 35, 39, 119, 235, 215, 231, 226, 93, 23}
	if got := correct(data, 10); !bytes.Equal(got, want) {
		t.Errorf("correct() = %v, want %v", got, want)
	}
}

// Values from the tables in the QR code standard.
func TestFormatAndVersionNumbers(t *testing.T) {
	for mask, want := range []int{0b101010000010010, 0b101000100100101, 0b101111001111100, 0b101101101001011,
		0b100010111111001, 0b100000011001110, 0b100111110010111, 0b100101010100000} {
		if got := formatBits(mask); got != want {
			t.Errorf("formatBits(%d) = %015b, want %015b", mask, got, want)
		}
	}
	if got := versionBits(7); got != 0b000111110010010100 {
		t.Errorf("versionBits(7) = %018b", got)
	}
}

// reference.txt was drawn by another encoder, node-qrcode: text, mask, modules.
func TestMatchesAnotherEncoder(t *testing.T) {
	raw, err := os.ReadFile("testdata/reference.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, block := range strings.Split(strings.TrimSpace(string(raw)), "\n\n") {
		lines := strings.Split(block, "\n")
		text, rows := lines[0], lines[2:]
		mask, err := strconv.Atoi(lines[1])
		if err != nil {
			t.Fatal(err)
		}
		version := (len(rows) - 17) / 4
		l := layouts[version-1]
		code := draw(version, l, interleave(l, dataBytes(text, l.capacity())), mask)
		for r, row := range rows {
			var got strings.Builder
			for _, dark := range code[r] {
				got.WriteByte(map[bool]byte{true: '#', false: '.'}[dark])
			}
			if got.String() != row {
				t.Errorf("version %d row %d:\n got %s\nwant %s", version, r, got.String(), row)
			}
		}
		chosen, err := Encode(text)
		if err != nil || len(chosen) != len(rows) {
			t.Errorf("Encode picked size %d, want %d (%v)", len(chosen), len(rows), err)
		}
	}
}

func TestTooLong(t *testing.T) {
	if _, err := Encode(strings.Repeat("x", 181)); !errors.Is(err, fault.Internal) {
		t.Errorf("err = %v", err)
	}
	if _, err := Encode(strings.Repeat("x", 180)); err != nil {
		t.Errorf("180 bytes should fit: %v", err)
	}
}
