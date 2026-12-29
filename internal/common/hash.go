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
)

// SHA256Hex returns the lowercase hex of the full SHA-256 digest of s.
//
// Callers keep their own semantic names (a credential hash, an invite-token hash,
// a content fingerprint); only the digest and its rendering live here, so the
// "sha256 then hex" body is written once instead of once per key.
func SHA256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// contentHashBytes is how much of the digest names stored content: 16 bytes, i.e.
// 32 hex characters of a sha256.
//
// The rest of the digest would only widen a primary key and every log line that
// quotes it, and 128 bits already leaves a collision unreachable for any stored
// set (the birthday bound for a billion contents is about 1e-21). The value is a
// number rather than a literal so the width lives in one place for every table
// that keys a row by content.
const contentHashBytes = 16

// ContentHash names stored text by its content, as the first 128 bits of a
// SHA-256 digest in lowercase hex.
//
// It runs over the bytes exactly as a row stores them, so "the row whose hash is
// H holds the content H describes" is true without a codec in between. A caller
// whose bytes are canonical (a document set ordered by id, a configuration
// snapshot as marshalled JSON) gets the content-addressing guarantee: the same
// content always hashes the same, and an unchanged value costs no second row.
//
// Nothing here knows what the content is; that is what lets a document set and a
// configuration snapshot share one identity rule instead of one sha256 call each.
func ContentHash(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:contentHashBytes])
}

// ShortHash trims a content hash to the prefix that identifies it in a log line,
// leaving a hash that is already short unchanged.
func ShortHash(s string) string {
	const keep = 8
	if len(s) <= keep {
		return s
	}
	return s[:keep]
}
