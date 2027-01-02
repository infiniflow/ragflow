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

package file

import (
	"mime/multipart"
	"strings"
	"testing"
)

// TestFileService_UploadRejectsSeparatorOnlyFilename covers a multipart part
// whose filename is only path separators. multipart.Part.FileName normalizes
// the part name with filepath.Base, so a part declared as "/" reaches the
// service as "/" and the handler only rejects an empty name. parseFilePath
// then yields no components while the parent-only id list still has one entry,
// and the folder selection indexed idList[len-2] on a one-element slice.
func TestFileService_UploadRejectsSeparatorOnlyFilename(t *testing.T) {
	parent, store := seedParentFolderAndFakeStorage(t)

	for _, tc := range []struct {
		label string
		fh    *multipart.FileHeader
	}{
		// Through HTTP, multipart normalizes any separator-only part name to "/".
		{"multipart root", makeUploadInfoHeader(t, "/", []byte("x"))},
		// A direct service caller bypasses multipart normalization.
		{"direct double separator", &multipart.FileHeader{Filename: "//"}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			_, err := testFileService().UploadFile(
				fileTestContext(t, "tenant-1", "tenant-1"),
				parent.ID, []*multipart.FileHeader{tc.fh}, 1024,
			)
			if err == nil {
				t.Fatalf("UploadFile accepted filename %q, want a validation error", tc.fh.Filename)
			}
			if !strings.Contains(err.Error(), "invalid filename") {
				t.Errorf("err = %v, want it to reject the filename", err)
			}
			if store.lastFnm != "" {
				t.Errorf("object %q was written before the filename was validated", store.lastFnm)
			}
		})
	}
}
