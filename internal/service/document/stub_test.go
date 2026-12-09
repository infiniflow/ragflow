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

package document

import (
	"testing"

	"gorm.io/gorm"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/service"
)

// expectsBlobRetained reports that the community edition removes the blob with
// the row: it keeps no content history, so nothing would read the object again.
func expectsBlobRetained() bool { return false }

// countRemovedDocuments is zero in the community edition: no removal row is written.
func countRemovedDocuments(_ *testing.T, _ *gorm.DB, _ string) int64 { return 0 }

// migrateDatasetVersionTableEE is a no-op: the community edition keeps no
// dataset history, so its test database needs no version table.
func migrateDatasetVersionTableEE(_ *testing.T, _ *gorm.DB) {}

// installMetadataHistoryStoreEE is a no-op: the community edition keeps no
// metadata states, so there is no store to stand in for the document engine.
func installMetadataHistoryStoreEE(_ *testing.T) {}

func TestBatchUpdateDocumentMetadatasAuthorizesTheDatasetBeforeRecordingTypes(t *testing.T) {
	// Community edition checks dataset write access even when no documents
	// are selected. Enterprise edition checks writes on the selected documents.
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0) // owned by user-1
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)

	engine := newMetadataDocEngine(
		map[string]map[string]interface{}{},
		map[string]string{"doc-1": "kb-1"},
	)
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	stranger := documentTestActorContext(t.Context(), "user-2", "tenant-1")
	_, code, err := svc.BatchUpdateDocumentMetadatas(stranger, "kb-1", nil,
		[]MetadataUpdate{{Key: "x", Value: "1", ValueType: common.MetadataTypeNumber}}, nil)
	if err == nil || code == common.CodeSuccess {
		t.Fatalf("an unauthorized batch must be refused, got code=%v err=%v", code, err)
	}
	registered, err := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(t.Context(), dao.DB, "kb-1", []string{"x"})
	if err != nil {
		t.Fatalf("GetTypesByKB: %v", err)
	}
	if _, ok := registered["x"]; ok {
		t.Fatalf("registered = %#v, want no row written by a refused request", registered)
	}
}
