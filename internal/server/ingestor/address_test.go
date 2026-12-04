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

package ingestor

import "testing"

func TestIngestorListenAddrBindsConfiguredHost(t *testing.T) {
	cases := []struct {
		name string
		host string
		port int
		want string
	}{
		{"ipv4", "127.0.0.1", 9383, "127.0.0.1:9383"},
		{"wildcard", "0.0.0.0", 9383, "0.0.0.0:9383"},
		{"ipv6", "::1", 9383, "[::1]:9383"},
		{"empty host", "", 9383, ":9383"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ingestorListenAddr(tc.host, tc.port); got != tc.want {
				t.Fatalf("ingestorListenAddr(%q, %d) = %q, want %q", tc.host, tc.port, got, tc.want)
			}
		})
	}
}
