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

package common

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// TestSHA256HexMatchesStdlib pins the shared helper to the digest every caller
// used to write inline: the full 32 bytes as lowercase hex, no trimming.
func TestSHA256HexMatchesStdlib(t *testing.T) {
	for _, value := range []string{"", "token", "\x00binary\xff"} {
		sum := sha256.Sum256([]byte(value))
		if got, want := SHA256Hex(value), hex.EncodeToString(sum[:]); got != want {
			t.Fatalf("SHA256Hex(%q) = %q, want %q", value, got, want)
		}
		if got := len(SHA256Hex(value)); got != 64 {
			t.Fatalf("SHA256Hex(%q) is %d hex characters, want 64", value, got)
		}
	}
}

// TestContentHashNamesStoredText pins the identity every content-addressed row
// relies on: the digest is the first 128 bits of the sha256 of the bytes exactly
// as stored, rendered as 32 lowercase hex characters. Widening or narrowing it
// would orphan every row already keyed by a hash this function produced.
func TestContentHashNamesStoredText(t *testing.T) {
	for _, raw := range [][]byte{[]byte("[]"), []byte(`["doc-1","doc-2"]`), []byte("\x00binary\xff")} {
		sum := sha256.Sum256(raw)
		want := hex.EncodeToString(sum[:contentHashBytes])
		if got := ContentHash(raw); got != want {
			t.Fatalf("ContentHash(%q) = %q, want %q", raw, got, want)
		}
		if got := len(ContentHash(raw)); got != 32 {
			t.Fatalf("ContentHash(%q) is %d hex characters, want 32", raw, got)
		}
	}
}

// TestContentHashSeparatesDifferentContent keeps two states from sharing a row.
func TestContentHashSeparatesDifferentContent(t *testing.T) {
	if ContentHash([]byte(`["doc-1"]`)) == ContentHash([]byte(`["doc-1","doc-2"]`)) {
		t.Fatal("two different sets share one hash")
	}
}

// TestShortHashKeepsEightCharacters covers both branches: a full hash keeps its
// first eight characters, and a value already shorter is returned untouched.
func TestShortHashKeepsEightCharacters(t *testing.T) {
	full := SHA256Hex("dataset")
	if got, want := ShortHash(full), full[:8]; got != want {
		t.Fatalf("ShortHash(full) = %q, want %q", got, want)
	}
	if got := ShortHash("abc"); got != "abc" {
		t.Fatalf("ShortHash(short) = %q, want it unchanged", got)
	}
}
