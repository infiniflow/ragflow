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
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/permission"
	"ragflow/internal/service/file"

	"github.com/gin-gonic/gin"
)

func TestMoveFilesCleanupWarning(t *testing.T) {
	for _, tc := range []struct {
		name        string
		err         error
		wantWarning bool
	}{
		{"clean", nil, false},
		{"old copy may remain", file.ErrMoveCleanup, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			respondMoveFiles(c, tc.err)
			var body struct {
				Code    common.ErrorCode `json:"code"`
				Message string           `json:"message"`
				Data    map[string]bool  `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Code != common.CodeSuccess {
				t.Fatalf("expected a successful move, got %s", w.Body)
			}
			if body.Data["source_cleanup_incomplete"] != tc.wantWarning || strings.Contains(body.Message, "old copy") != tc.wantWarning {
				t.Fatalf("cleanup warning mismatch, got %s", w.Body)
			}
		})
	}
}

func TestMoveFilesPartialCleanupWithPermissionError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cause   error
		code    common.ErrorCode
		message string
	}{
		{"hidden denial", permission.ErrPermissionDenied, common.CodeNotFound, "Resource not found"},
		{"unauthenticated", permission.ErrUnauthenticated, common.CodeUnauthorized, "Authentication required"},
		{"coded denial", &common.CodedError{Code: common.CodeForbidden, Message: "Operation forbidden"}, common.CodeForbidden, "Operation forbidden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(w)
			err := fmt.Errorf("private destination: %w (%w)", tc.cause, file.ErrPartialMoveCleanup)
			respondMoveFiles(c, err)
			var body struct {
				Code    common.ErrorCode `json:"code"`
				Message string           `json:"message"`
			}
			want := tc.message + " (" + file.ErrPartialMoveCleanup.Error() + ")"
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Code != tc.code || body.Message != want {
				t.Fatalf("expected sanitized refusal with one warning, got %s", w.Body)
			}
		})
	}
}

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
