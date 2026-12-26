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

import "testing"

// The accepted hashes were written by werkzeug 3.1.9: generate_password_hash("correct horse", method).
// The iteration counts are low to keep the test fast.
func TestCheckWerkzeugPassword(t *testing.T) {
	const (
		sha256Hash = "pbkdf2:sha256:1000$DEIhQB9zVHUV9QW3$1d310a233d5a002d1c2055dfede00480a1817b058acdfa9b5c41cafc823a282e"
		sha512Hash = "pbkdf2:sha512:1000$jTYmgWdD6WmX8gBT$46ce3cc17647a6a036af7ff30896969a23eabdaa214d537c60f74f483224fe62e36031bd370cbf8ddbe9fe599ab956740a57034b8b368c88a60d78eb44c68002"
		scryptHash = "scrypt:1024:8:1$H3QOSccp0YQLGFkz$8f4daa83efdbaec133d90b1cb3fcb2566675afdf285c7f8c204d51aea0593b48cefd824c548da118054b3052aed6ebc1d01f93457e06d8fd48b04d892043b757"
	)

	for name, hash := range map[string]string{
		"pbkdf2 sha256": sha256Hash,
		"pbkdf2 sha512": sha512Hash,
		"scrypt":        scryptHash,
	} {
		t.Run(name, func(t *testing.T) {
			if !CheckWerkzeugPassword("correct horse", hash) {
				t.Error("the right password was rejected")
			}
			if CheckWerkzeugPassword("wrong horse", hash) {
				t.Error("a wrong password was accepted")
			}
		})
	}

	for name, hash := range map[string]string{
		"empty digest":          "pbkdf2:sha256:1000$DEIhQB9zVHUV9QW3$",
		"truncated digest":      sha256Hash[:len(sha256Hash)-2],
		"digest is not hex":     "pbkdf2:sha256:1000$DEIhQB9zVHUV9QW3$not-hex",
		"no iterations":         "pbkdf2:sha256$DEIhQB9zVHUV9QW3$1d31",
		"zero iterations":       "pbkdf2:sha256:0$DEIhQB9zVHUV9QW3$1d31",
		"unknown digest method": "pbkdf2:md4:1000$DEIhQB9zVHUV9QW3$1d31",
		"empty scrypt digest":   "scrypt:1024:8:1$H3QOSccp0YQLGFkz$",
	} {
		t.Run(name, func(t *testing.T) {
			if CheckWerkzeugPassword("correct horse", hash) {
				t.Errorf("%q was accepted", hash)
			}
		})
	}
}
