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

//go:build desktop

package desktop

import "testing"

func TestCandidateMountRootAllPlatforms(t *testing.T) {
	cases := []struct {
		goos string
		path string
		want string
	}{
		{"darwin", "/Volumes/ExtDisk/ragflow", "/Volumes/ExtDisk"},
		{"darwin", "/Users/alice/.ragflow", ""},
		{"darwin", "/Volumes", ""},
		{"linux", "/run/media/alice/USB32/ragflow", "/run/media/alice/USB32"},
		{"linux", "/media/alice/USB32/ragflow", "/media/alice/USB32"},
		{"linux", "/mnt/nas/ragflow", "/mnt/nas"},
		{"linux", "/home/alice/.ragflow", ""},
		{"windows", `D:\ragflow\data`, `D:\`},
		{"windows", "D:/ragflow/data", `D:\`},
		{"windows", `C:\Users\alice\.ragflow`, ""},
		{"windows", `c:\RAGFLOW`, ""},
		{"windows", `\\nasbox\share\ragflow`, `\\nasbox\share`},
	}
	for _, tc := range cases {
		if got := candidateMountRoot(tc.goos, tc.path); got != tc.want {
			t.Errorf("candidateMountRoot(%s, %q) = %q, want %q", tc.goos, tc.path, got, tc.want)
		}
	}
}
