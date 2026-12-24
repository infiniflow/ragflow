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
	"bytes"
	"mime"
	"net/http"
	"strings"
)

// ocrPDFHeaderWindow is how far into the file a PDF header may start;
// PDF readers accept leading bytes before %PDF- within the first kilobyte.
const ocrPDFHeaderWindow = 1024

// ocrMIMEType returns the bare media type of content for the OCR data
// URL. Image signatures are trusted first; otherwise PDFs are recognised even
// when bytes precede the header, which content sniffing alone reports as
// text/plain.
func ocrMIMEType(content []byte) string {
	mediaType, _, err := mime.ParseMediaType(http.DetectContentType(content))
	if err == nil && strings.HasPrefix(mediaType, "image/") {
		return mediaType
	}
	if bytes.Contains(content[:min(len(content), ocrPDFHeaderWindow)], []byte("%PDF-")) {
		return "application/pdf"
	}
	if err != nil {
		return "application/octet-stream"
	}
	return mediaType
}
