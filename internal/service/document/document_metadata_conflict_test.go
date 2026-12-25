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

package document

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/service"
)

type conflictAwareMetadataEngine struct {
	*metadataDocEngine
	failFirstWith error
	updateCalls   int
}

func (e *conflictAwareMetadataEngine) UpdateMetadata(ctx context.Context, docID, datasetID string, meta map[string]interface{}, tenantID string) error {
	e.updateCalls++
	if e.updateCalls == 1 && e.failFirstWith != nil {
		return e.failFirstWith
	}
	return e.metadataDocEngine.UpdateMetadata(ctx, docID, datasetID, meta, tenantID)
}

func TestFailDocumentMetadataWriteSkipsRestoreOnVersionConflict(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc.txt", 0, 0)

	// Simulate a concurrent winner already holding "winner" in the engine
	// while this request's stale pre-image was "stale".
	winner := map[string]interface{}{"author": "winner"}
	staleBefore := map[string]interface{}{"author": "stale"}
	engine := &conflictAwareMetadataEngine{
		metadataDocEngine: newMetadataDocEngine(
			map[string]map[string]interface{}{"doc-1": winner},
			map[string]string{"doc-1": "kb-1"},
		),
	}
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)

	cause := fmt.Errorf("failed to update metadata: %w", enginetypes.ErrVersionConflict)
	err := svc.failDocumentMetadataWrite(t.Context(), "doc-1", staleBefore, nil, cause)
	if !errors.Is(err, enginetypes.ErrVersionConflict) {
		t.Fatalf("err = %v, want ErrVersionConflict", err)
	}
	if engine.updateCalls != 0 {
		t.Fatalf("expected 0 compensating UpdateMetadata calls on ErrVersionConflict, got %d", engine.updateCalls)
	}
	if !reflect.DeepEqual(engine.records["doc-1"], winner) {
		t.Fatalf("stored metadata = %#v, want concurrent winner %#v untouched", engine.records["doc-1"], winner)
	}
}
