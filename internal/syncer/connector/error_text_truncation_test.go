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

package connector

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Connector error text is capped before it is reported. The cap must fall
// between characters: a byte cut through a multi-byte character leaves
// invalid UTF-8 in the message.
func TestConnectorErrorTextIsCappedOnRuneBoundary(t *testing.T) {
	// "x" shifts the 3-byte characters so neither byte 200 nor byte 300
	// lands on a character boundary.
	body := "x" + strings.Repeat("错", 400)

	cases := []struct {
		name  string
		limit int
		cut   func(string) string
	}{
		{"salesforce", 200, func(s string) string { return oauth2TokenErrorDetail([]byte(s)) }},
		{"azure_blob", azureBlobErrorMessageLimit, truncateAzureBlobMessage},
		{"azure_devops", 300, func(s string) string { return truncateAzureDevOpsBody([]byte(s)) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.cut(body)
			if !utf8.ValidString(got) {
				t.Fatalf("error text is not valid UTF-8: ends in %q", got[len(got)-6:])
			}
			if n := utf8.RuneCountInString(got); n != tc.limit {
				t.Fatalf("error text has %d characters, want %d", n, tc.limit)
			}

			ascii := strings.Repeat("a", tc.limit+50)
			if got := tc.cut(ascii); got != ascii[:tc.limit] {
				t.Fatalf("ASCII cap changed: %d bytes", len(got))
			}
			if got := tc.cut("short"); got != "short" {
				t.Fatalf("short text changed: %q", got)
			}
		})
	}
}
