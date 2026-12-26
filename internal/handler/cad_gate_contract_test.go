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
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/gin-gonic/gin"
	"ragflow/internal/common"
	"ragflow/internal/license"
	"ragflow/internal/service"
)

type featureDeniedParseService struct{ *fakeDocumentService }

func (*featureDeniedParseService) IngestDocuments(context.Context, string, []string) ([]*service.ParseDocumentResponse, error) {
	return nil, fmt.Errorf("CAD parsing: %w", license.ErrFeatureDisabled)
}

func TestCADParseEndpointsReturnForbiddenContract(t *testing.T) {
	for _, entry := range []string{"ingest", "dataset_parse"} {
		t.Run(entry, func(t *testing.T) {
			fake := &featureDeniedParseService{&fakeDocumentService{ingestCode: common.CodeForbidden, ingestErr: fmt.Errorf("CAD parsing: %w", license.ErrFeatureDisabled)}}
			h := &DocumentHandler{documentService: fake}
			path, body := "/api/v1/documents/ingest", `{"doc_ids":["doc-1"],"run":"1"}`
			if entry == "dataset_parse" {
				path, body = "/api/v1/datasets/kb-1/documents/parse", `{"document_ids":["doc-1"]}`
			}
			c, w := setupGinContextWithUser(http.MethodPost, path, body)
			c.Params = gin.Params{{Key: "dataset_id", Value: "kb-1"}}
			if entry == "ingest" {
				h.Ingest(c)
			} else {
				h.StartIngestionTask(c)
			}
			var response struct {
				Code    common.ErrorCode `json:"code"`
				Message string           `json:"message"`
				Data    any              `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			if w.Code != http.StatusForbidden || response.Code != common.CodeForbidden || response.Message != fake.ingestErr.Error() || response.Data != nil {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			t.Logf("POST %s => HTTP %d %s", path, w.Code, w.Body.String())
		})
	}
}
