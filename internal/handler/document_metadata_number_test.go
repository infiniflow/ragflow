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
	"net/http"
	"net/url"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"

	"ragflow/internal/service/dataset"
)

func TestParseMetadataQueryPreservesLargeNumbers(t *testing.T) {
	values := url.Values{}
	values.Set("metadata", `{"knowledgeId":2032273011357839367,"sourceTime":4102415999000,"count":1.0}`)
	got, err := parseMetadataQuery(values)
	if err != nil {
		t.Fatalf("parseMetadataQuery: %v", err)
	}
	want := map[string][]string{
		"knowledgeId": {"2032273011357839367"},
		"sourceTime":  {"4102415999000"},
		"count":       {"1"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseMetadataQuery = %#v, want %#v", got, want)
	}
}

func TestMetadataBatchUpdateBodyPreservesLargeNumbers(t *testing.T) {
	setupDocumentPermissionDB(t, true)
	fake := &fakeDocumentService{}
	h := &DocumentHandler{documentService: fake, datasetService: dataset.NewDatasetService()}
	body := `{"selector":{"document_ids":["doc-1"]},"updates":[{"key":"knowledgeId","value":2032273011357839367,"value_type":"number"}],"deletes":[{"key":"oldId","value":4102415999000}]}`
	c, w := setupGinContextWithUser(http.MethodPost, "/api/v1/datasets/kb-owner/metadata/update", body)
	c.Params = gin.Params{{Key: "dataset_id", Value: "kb-owner"}}
	setGinContextSubject(c, "user-1", "tenant-owner")
	h.MetadataBatchUpdate(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	if !fake.batchMetaCalled {
		t.Fatalf("BatchUpdateDocumentMetadatas was not called: %s", w.Body.String())
	}
	if len(fake.batchMetaUpdates) != 1 {
		t.Fatalf("updates = %#v, want 1", fake.batchMetaUpdates)
	}
	if fake.batchMetaUpdates[0].Value != json.Number("2032273011357839367") {
		t.Fatalf("update value = %#v (%T), want json.Number exact", fake.batchMetaUpdates[0].Value, fake.batchMetaUpdates[0].Value)
	}
	if len(fake.batchMetaDeletes) != 1 || fake.batchMetaDeletes[0].Value != json.Number("4102415999000") {
		t.Fatalf("deletes = %#v, want exact json.Number", fake.batchMetaDeletes)
	}
}

func TestUpdateDatasetDocumentMetaFieldsPreservesLargeNumbers(t *testing.T) {
	fake := &fakeDocumentService{}
	h := &DocumentHandler{documentService: fake, datasetService: dataset.NewDatasetService()}
	body := `{"name":"doc.pdf","meta_fields":{"knowledgeId":2032273011357839367,"sourceTime":4102415999000}}`
	c, w := setupGinContextWithUser(http.MethodPut, "/api/v1/datasets/kb-owner/documents/doc-1", body)
	c.Params = gin.Params{
		{Key: "dataset_id", Value: "kb-owner"},
		{Key: "document_id", Value: "doc-1"},
	}
	setGinContextSubject(c, "user-1", "tenant-1")
	h.UpdateDatasetDocument(c)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	if !fake.updateDatasetDocCalled || fake.updateDatasetDocReq == nil {
		t.Fatalf("UpdateDatasetDocument was not called: %s", w.Body.String())
	}
	meta := fake.updateDatasetDocReq.MetaFields
	if meta["knowledgeId"] != json.Number("2032273011357839367") {
		t.Fatalf("knowledgeId = %#v (%T), want json.Number exact", meta["knowledgeId"], meta["knowledgeId"])
	}
	if meta["sourceTime"] != json.Number("4102415999000") {
		t.Fatalf("sourceTime = %#v (%T), want json.Number exact", meta["sourceTime"], meta["sourceTime"])
	}
}
