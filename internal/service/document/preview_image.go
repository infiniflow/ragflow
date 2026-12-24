//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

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
