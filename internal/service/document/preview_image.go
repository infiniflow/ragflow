package document

import (
	"bytes"
	"fmt"
	"image/png"

	"golang.org/x/image/tiff"
)

// Browser image elements cannot decode TIFF. Keep the stored source unchanged
// and convert only the representation returned by document preview endpoints.
const maxPreviewTIFFPixels = 40_000_000

func convertTIFFToPNG(data []byte) ([]byte, bool, error) {
	if !isTIFF(data) {
		return data, false, nil
	}

	config, err := tiff.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, true, fmt.Errorf("decode TIFF config: %w", err)
	}
	if config.Width <= 0 || config.Height <= 0 || config.Width > maxPreviewTIFFPixels/config.Height {
		return nil, true, fmt.Errorf("TIFF dimensions %dx%d exceed preview limits", config.Width, config.Height)
	}

	img, err := tiff.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, true, fmt.Errorf("decode TIFF: %w", err)
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		return nil, true, fmt.Errorf("encode TIFF preview as PNG: %w", err)
	}
	return encoded.Bytes(), true, nil
}

func isTIFF(data []byte) bool {
	return bytes.HasPrefix(data, []byte("II*\x00")) || bytes.HasPrefix(data, []byte("MM\x00*"))
}
