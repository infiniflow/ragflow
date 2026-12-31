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

//go:build desktop && windows

package filesystem

import (
	"strings"
	"testing"
)

func TestVolumeRootNormalizesDriveAndUNC(t *testing.T) {
	cases := []struct {
		path      string
		wantRoot  string
		wantIsUNC bool
		wantOK    bool
	}{
		{`C:\Users\me`, `C:\`, false, true},
		{`c:\Users\me`, `c:\`, false, true},
		{`\\server\share\folder`, `\\server\share\`, true, true},
		{`\\?\C:\Users\me`, `C:\`, false, true},
		{`\\?\UNC\server\share\folder`, `\\server\share\`, true, true},
		{`relative\path`, ``, false, false},
		{`\\server`, ``, false, false},
		{``, ``, false, false},
	}
	for _, tc := range cases {
		root, isUNC := volumeRoot(tc.path)
		if root != tc.wantRoot || isUNC != tc.wantIsUNC || (root != "") != tc.wantOK {
			t.Fatalf("volumeRoot(%q) = %q, /%v/ want %q /%v/", tc.path, root, isUNC, tc.wantRoot, tc.wantIsUNC)
		}
	}
}

// A UNC share path must produce a non-empty identity based on the share itself
// instead of falling back to an empty string that disables the volume guard.
func TestRootIdentityHandlesUNCPath(t *testing.T) {
	id := rootIdentity(`\\server\share\folder`)
	if id == "" {
		t.Fatal("UNC path produced an empty identity")
	}
	if !strings.HasPrefix(id, "v2:") {
		t.Fatalf("UNC identity = %q, want v2: prefix", id)
	}
	upper := rootIdentity(`\\SERVER\SHARE\other`)
	if upper != id {
		t.Fatalf("UNC identity is case-sensitive: %q vs %q", id, upper)
	}
}
