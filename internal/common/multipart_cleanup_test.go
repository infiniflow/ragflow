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
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type multipartCleanupTestKey struct{}

const multipartCleanupTestPanic = "handler failed after parsing the upload"

// TestMultipartFormCleanupRemovesSpilledParts uploads a file larger than the
// in-memory limit through a gin chain whose first middleware swaps c.Request
// for a WithContext copy, as the auth middleware does. Without the cleanup the
// spilled part stays on disk after the response; with it, nothing is left.
func TestMultipartFormCleanupRemovesSpilledParts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		withCleanup, panics bool
	}{{false, false}, {true, false}, {true, true}} {
		withCleanup := tc.withCleanup
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)
		t.Setenv("TMP", tmp)
		t.Setenv("TEMP", tmp)

		var parsed bool
		var recovered any
		engine := gin.New()
		engine.Use(gin.CustomRecovery(func(c *gin.Context, err any) {
			recovered = err
			c.AbortWithStatus(http.StatusOK)
		}))
		if withCleanup {
			engine.Use(MultipartFormCleanup())
		}
		engine.Use(func(c *gin.Context) {
			c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), multipartCleanupTestKey{}, "user"))
			c.Next()
		})
		engine.POST("/upload", func(c *gin.Context) {
			if err := c.Request.ParseMultipartForm(1 << 10); err != nil {
				c.Status(http.StatusBadRequest)
				return
			}
			parsed = true
			if tc.panics {
				panic(multipartCleanupTestPanic)
			}
			c.Status(http.StatusOK)
		})

		srv := httptest.NewServer(engine)
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		part, err := w.CreateFormFile("file", "big.pdf")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte(strings.Repeat("x", 64<<10)))
		_ = w.Close()
		resp, err := http.Post(srv.URL+"/upload", w.FormDataContentType(), &body)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		srv.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("upload status = %d", resp.StatusCode)
		}
		if !parsed {
			t.Fatalf("handler did not parse the upload (cleanup %v, panics %v)", withCleanup, tc.panics)
		}
		if tc.panics && recovered != multipartCleanupTestPanic {
			t.Fatalf("recovered %v, want the handler panic %q", recovered, multipartCleanupTestPanic)
		}
		if !tc.panics && recovered != nil {
			t.Fatalf("unexpected panic %v (cleanup %v)", recovered, withCleanup)
		}

		left, _ := filepath.Glob(filepath.Join(tmp, "multipart-*"))
		switch {
		case !withCleanup && len(left) == 0:
			t.Fatal("control: expected the spilled part to leak without the cleanup middleware")
		case withCleanup && len(left) != 0:
			t.Fatalf("cleanup middleware left %d temp files (handler panicked: %v): %v", len(left), tc.panics, left)
		}
		_ = os.RemoveAll(tmp)
	}
}
