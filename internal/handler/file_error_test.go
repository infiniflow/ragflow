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

package handler

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/permission"

	"github.com/gin-gonic/gin"
)

func TestRespondFileServiceError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name string
		err  error
		code int
		msg  string
	}{{"authorization", permission.ErrPermissionDenied, int(common.CodeNotFound), "Resource not found"}} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			respondFileServiceError(c, tc.err)
			if w.Code != 200 {
				t.Fatalf("HTTP status = %d, want 200", w.Code)
			}
			var body struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Code != tc.code || body.Message != tc.msg {
				t.Fatalf("body = %s, want code=%d message=%q", w.Body, tc.code, tc.msg)
			}
		})
	}
}

// TestUploadFileHandler_CleansUpMultipartTempFiles verifies that temporary files
// spooled to disk during file uploads are removed after handler completion.
func TestUploadFileHandler_CleansUpMultipartTempFiles(t *testing.T) {
	c, w := setupUploadContext(t, "/api/v1/files", map[string]string{"parent_id": "root-1"}, "temp.txt", []byte("file upload spooled to disk"))
	tempPath := spooledTempPath(t, c, "file")
	// Trigger the early "No file selected!" return while the spooled file still
	// belongs to the parsed form, proving cleanup runs on an error exit too.
	c.Request.MultipartForm.File["other"] = c.Request.MultipartForm.File["file"]
	delete(c.Request.MultipartForm.File, "file")

	h := &FileHandler{}
	h.UploadFile(c)

	if w.Code != 200 || w.Body.Len() == 0 {
		t.Fatalf("expected an error response body, got status=%d body=%q", w.Code, w.Body.String())
	}
	requireTempFileGone(t, tempPath)
}
