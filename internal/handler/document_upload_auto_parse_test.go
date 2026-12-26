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

//go:build !ee

package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/service"
	"ragflow/internal/service/dataset"
)

func TestUploadDocumentsHandler_AutoParseQueryParam(t *testing.T) {
	db := setupUploadHandlerDB(t, "admin")
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	fake := &fakeDocumentService{
		uploadLocalData: []map[string]interface{}{{
			"id": "doc-1", "kb_id": "ds-1", "parser_id": "naive", "chunk_num": int64(0), "token_num": int64(0), "name": "a.txt",
		}},
		ingestResults: []*service.ParseDocumentResponse{{
			DocumentID: "doc-1",
			Result:     "task_id:task-1",
		}},
	}
	h := &DocumentHandler{documentService: fake, datasetService: dataset.NewDatasetService()}

	c, w := setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=local&auto_parse=true", nil, "a.txt", []byte("abc"))
	h.UploadDocuments(c)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if !fake.ingestCalled || len(fake.ingestDocIDs) != 1 || fake.ingestDocIDs[0] != "doc-1" {
		t.Fatalf("expected IngestDocuments for doc-1, got called=%v ids=%v", fake.ingestCalled, fake.ingestDocIDs)
	}
	var resp struct {
		Code int                      `json:"code"`
		Data []map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp.Code != int(common.CodeSuccess) || len(resp.Data) != 1 {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if resp.Data[0]["ingestion_status"] != "RUNNING" {
		t.Fatalf("expected ingestion_status=RUNNING, got %v", resp.Data[0]["ingestion_status"])
	}
}

func TestUploadDocumentsHandler_AutoParseFormFieldAndDefaultFalse(t *testing.T) {
	db := setupUploadHandlerDB(t, "admin")
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	// Default (omitted) does not trigger IngestDocuments
	fake := &fakeDocumentService{
		uploadLocalData: []map[string]interface{}{{
			"id": "doc-1", "kb_id": "ds-1", "parser_id": "naive", "chunk_num": int64(0), "token_num": int64(0), "name": "a.txt",
		}},
	}
	h := &DocumentHandler{documentService: fake, datasetService: dataset.NewDatasetService()}
	c, _ := setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=local", nil, "a.txt", []byte("abc"))
	h.UploadDocuments(c)
	if fake.ingestCalled {
		t.Fatal("expected IngestDocuments not to be called when auto_parse is omitted")
	}

	// Form field auto_parse=true triggers IngestDocuments
	c2, w2 := setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=local", map[string]string{"auto_parse": "true"}, "a.txt", []byte("abc"))
	h.UploadDocuments(c2)
	if w2.Code != http.StatusOK || !fake.ingestCalled {
		t.Fatalf("expected form auto_parse=true to trigger IngestDocuments, code=%d called=%v", w2.Code, fake.ingestCalled)
	}
}

func TestUploadDocumentsHandler_AutoParseInvalidValue(t *testing.T) {
	db := setupUploadHandlerDB(t, "admin")
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	fake := &fakeDocumentService{}
	h := &DocumentHandler{documentService: fake, datasetService: dataset.NewDatasetService()}
	c, w := setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=local&auto_parse=notabool", nil, "a.txt", []byte("abc"))
	h.UploadDocuments(c)

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp["code"] != float64(common.CodeArgumentError) {
		t.Fatalf("expected CodeArgumentError, got %v", resp)
	}
	if fake.uploadLocalKB != nil || fake.ingestCalled {
		t.Fatal("invalid auto_parse should fail before uploading or ingesting")
	}
}

func TestUploadDocumentsHandler_AutoParseErrorSurfaced(t *testing.T) {
	db := setupUploadHandlerDB(t, "admin")
	orig := dao.DB
	dao.DB = db
	t.Cleanup(func() { dao.DB = orig })

	fake := &fakeDocumentService{
		uploadLocalData: []map[string]interface{}{{
			"id": "doc-1", "kb_id": "ds-1", "parser_id": "naive", "chunk_num": int64(0), "token_num": int64(0), "name": "a.txt",
		}},
		ingestErr: errors.New("queue unavailable"),
	}
	h := &DocumentHandler{documentService: fake, datasetService: dataset.NewDatasetService()}
	c, w := setupUploadContext(t, "/api/v1/datasets/ds-1/documents?type=local&auto_parse=true", nil, "a.txt", []byte("abc"))
	h.UploadDocuments(c)

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if resp["code"] != float64(common.CodeServerError) {
		t.Fatalf("expected CodeServerError when auto_parse fails, got %v", resp)
	}
	if data, ok := resp["data"].([]interface{}); !ok || len(data) != 1 {
		t.Fatalf("expected uploaded document metadata to still be returned, got %v", resp["data"])
	}
}
