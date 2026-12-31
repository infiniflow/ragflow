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

package media

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"testing"
)

func TestNormalizeBase64ImagePayloadByteLimit(t *testing.T) {
	for _, tc := range []struct {
		name, payload string
		limit         int
		want          string
		wantSize      int64
	}{
		{"negative_limit", "YQ", -1, "", 0},
		{"zero_limit", "YQ", 0, "", 0},
		{"exact_limit_padded", "YWI=", 2, "YWI=", 2},
		{"exact_limit_unpadded", "YWI", 2, "YWI=", 2},
		{"exact_limit_wrapped", "YW\r\nI", 2, "YWI=", 2},
		{"over_limit_padded", "YWI=", 1, "", 0},
		{"over_limit_unpadded", "YWI", 1, "", 0},
		{"over_encoded_limit", "YWJjZA==", 2, "", 0},
		{"data_after_padding", "G0==JbjQ", 16, "", 0},
		{"data_after_padding_long", "aMRFPqfZALtY6rw50P==Pn5d", 16, "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, size, _, ok := NormalizeBase64ImagePayload(tc.payload, tc.limit)
			if got != tc.want || ok != (tc.want != "") || size != tc.wantSize {
				t.Errorf("NormalizeBase64ImagePayload(%q, %d) = (%q, %d, %v), want (%q, %d, %v)",
					tc.payload, tc.limit, got, size, ok, tc.want, tc.wantSize, tc.want != "")
			}
		})
	}
}

func TestDecodeBase64ImagePayloadMatchesNormalize(t *testing.T) {
	for _, payload := range []string{
		"YQ==", "YQ", "YWJj", "YW\r\nJj", "YWI=",
		"", "Y?==", "YQ=", "YQ===", "Y=Q=", "Y", "G0==JbjQ",
	} {
		normalized, size, wantSum, ok := NormalizeBase64ImagePayload(payload, 16)
		data, decodeOK := decodeBase64ImagePayload(payload, 16)
		if ok != decodeOK {
			t.Errorf("payload %q: normalize ok=%v, decode ok=%v", payload, ok, decodeOK)
			continue
		}
		if !ok {
			continue
		}
		want, err := base64.StdEncoding.DecodeString(normalized)
		if err != nil {
			t.Fatalf("normalized payload %q does not decode: %v", normalized, err)
		}
		if !bytes.Equal(data, want) {
			t.Errorf("payload %q: decoded %q, want %q", payload, data, want)
		}
		if int64(len(data)) != size {
			t.Errorf("payload %q: size = %d, want %d", payload, len(data), size)
		}
		if sha256.Sum256(data) != wantSum {
			t.Errorf("payload %q: digest mismatch", payload)
		}
	}
}

// SVG sniffing must inspect a bounded prefix without copying a large payload.
func TestSVGSniffDoesNotCopyPayload(t *testing.T) {
	data := append([]byte(`<?xml version="1.0"?><SVG xmlns="http://www.w3.org/2000/svg">`), bytes.Repeat([]byte("X"), 1<<20)...)
	if !isSVGImage(data) {
		t.Fatal("SVG not recognized")
	}
	if allocations := testing.AllocsPerRun(10, func() { _ = isSVGImage(data) }); allocations != 0 {
		t.Fatalf("SVG sniff allocated %v times; want no payload copy", allocations)
	}
}

func TestDetectImageMIMEAVIFAndCommentedSVG(t *testing.T) {
	ftyp := func(major string, compatible ...string) []byte {
		body := append([]byte("ftyp"+major+"\x00\x00\x00\x00"), []byte(joinBrands(compatible))...)
		size := 4 + len(body)
		return append([]byte{byte(size >> 24), byte(size >> 16), byte(size >> 8), byte(size)}, body...)
	}
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"avif major brand", ftyp("avif", "mif1", "miaf"), "image/avif"},
		{"avif compatible brand", ftyp("mif1", "miaf", "avif"), "image/avif"},
		{"avis sequence", ftyp("avis"), "image/avif"},
		{"heic is not avif", ftyp("heic", "mif1"), ""},
		{"mp4 is not avif", ftyp("isom", "mp41"), ""},
		{"truncated ftyp", []byte("\x00\x00\x00\x18ftypav"), ""},
		{"svg with leading comment", []byte(`<!-- chart --><svg xmlns="http://www.w3.org/2000/svg"/>`), "image/svg+xml"},
		{"svg with bom and comments", []byte("\xef\xbb\xbf<!-- a -->\n<!-- b --> <svg/>"), "image/svg+xml"},
		{"svg with leading comment beyond 1024 bytes", append(append([]byte("<!-- "), bytes.Repeat([]byte("a"), 1100)...), []byte(" --><svg/>")...), "image/svg+xml"},
		{"svg with xml decl and comment", []byte(`<?xml version="1.0"?><!-- chart --><svg/>`), "image/svg+xml"},
		{"svg with xml decl and long comment beyond 1024 bytes", append(append([]byte(`<?xml version="1.0"?><!-- `), bytes.Repeat([]byte("b"), 1100)...), []byte(" --><svg/>")...), "image/svg+xml"},
		{"svg with multiple comments exceeding 1024 bytes", append(append(append(append([]byte("<!-- "), bytes.Repeat([]byte("x"), 600)...), []byte(" -->\n<!-- ")...), bytes.Repeat([]byte("y"), 600)...), []byte(" --><svg/>")...), "image/svg+xml"},
		{"comment before non-svg root", []byte(`<!-- a --><html></html>`), ""},
		{"xml decl and comment before non-svg root", []byte(`<?xml version="1.0"?><!-- a --><html></html>`), ""},
		{"unterminated comment", []byte(`<!-- a <svg/>`), ""},
		{"unterminated comment after xml decl", []byte(`<?xml version="1.0"?><!-- a <svg/>`), ""},
	} {
		if got := DetectImageMIME(tc.data); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func joinBrands(brands []string) string {
	out := ""
	for _, b := range brands {
		out += b
	}
	return out
}

func TestDetectImageOrMetafileMIME(t *testing.T) {
	emf := make([]byte, 44)
	emf[0] = 1
	copy(emf[40:44], " EMF")
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"avif", []byte("\x00\x00\x00\x18ftypavif\x00\x00\x00\x00mif1miaf"), "image/avif"},
		{"commented svg", []byte(`<!-- note --><svg/>`), "image/svg+xml"},
		{"emf", emf, "image/x-emf"},
		{"unknown", []byte("plain text"), ""},
	} {
		if got := DetectImageOrMetafileMIME(tc.data); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
