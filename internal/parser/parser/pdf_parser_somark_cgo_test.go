//go:build cgo

package parser

import (
	"os"
	"testing"
)

// testdata/somark_aes256.pdf is encrypted with AES-256 (R=6) and an empty user
// password, which the pure-Go reader rejects ("256-bit encryption key"). Its
// four 612x792 pages cover the geometry soMarkPagePointSizes handles: a plain
// page, a CropBox, a CropBox with /Rotate 90, and a CropBox reaching past the
// MediaBox.
func TestSoMarkPagePointSizesEncryptedPDF(t *testing.T) {
	data, err := os.ReadFile("testdata/somark_aes256.pdf")
	if err != nil {
		t.Fatal(err)
	}
	want := [][2]float64{{612, 792}, {540, 720}, {720, 540}, {400, 792}}
	got := soMarkPagePointSizes(t.Context(), data)
	if len(got) != len(want) {
		t.Fatalf("got %d page sizes %v, want %v", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("page %d: size %v, want %v", i+1, got[i], want[i])
		}
	}
}
