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

import "testing"

func TestDecodeDataImageURL(t *testing.T) {
	for _, url := range []string{"data:image/png;base64,aGVsbG8=", "data:image/png;base64,aGVsbG8"} {
		mimeType, data, err := decodeDataImageURL(url)
		if err != nil {
			t.Fatalf("decodeDataImageURL(%q): %v", url, err)
		}
		if mimeType != "image/png" || string(data) != "hello" {
			t.Errorf("decodeDataImageURL(%q) = %q, %q; want image/png, hello", url, mimeType, data)
		}
	}
	for _, url := range []string{
		"https://example.com/a.png",
		"data:image/png,aGVsbG8=",
		"data:;base64,aGVsbG8=",
		"data:image/png;base64,",
		"data:image/png;base64,%%%",
	} {
		if _, _, err := decodeDataImageURL(url); err == nil {
			t.Errorf("decodeDataImageURL(%q) accepted, want an error", url)
		}
	}
}
