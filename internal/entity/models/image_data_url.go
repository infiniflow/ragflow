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

package models

import (
	"encoding/base64"
	"fmt"
	"strings"
)

// decodeDataImageURL parses an OpenAI-style image data URL,
// data:<mime>;base64,<payload>, and returns its MIME type and decoded bytes.
// The payload may be padded or unpadded standard base64, both of which the
// ingestion side produces. Errors carry no provider prefix; callers add it.
func decodeDataImageURL(imageURL string) (string, []byte, error) {
	const marker = ";base64,"
	header, payload, found := strings.Cut(strings.TrimPrefix(imageURL, "data:"), marker)
	if !strings.HasPrefix(imageURL, "data:") || !found || header == "" || payload == "" {
		return "", nil, fmt.Errorf("unsupported image data URL, want data:<mime>;base64,<data>")
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		var rawErr error
		if data, rawErr = base64.RawStdEncoding.DecodeString(payload); rawErr != nil {
			return "", nil, fmt.Errorf("invalid base64 image data: %w", err)
		}
	}
	return header, data, nil
}
