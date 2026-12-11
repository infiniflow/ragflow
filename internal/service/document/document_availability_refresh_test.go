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
	"testing"

	"ragflow/internal/dao"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
)

// flakyAvailabilityEngine is a doc store whose availability write fails a set
// number of times before it answers, so a retry can be observed without a real
// engine.
type flakyAvailabilityEngine struct {
	fakeChatDocEngine
	failuresLeft int
	searchCalls  int
	updateCalls  int
	updateValues []map[string]interface{}
}

func (e *flakyAvailabilityEngine) Search(_ context.Context, _ *enginetypes.SearchRequest) (*enginetypes.SearchResult, error) {
	e.searchCalls++
	return &enginetypes.SearchResult{Chunks: []map[string]interface{}{{"id": "source-1"}}, Total: 1}, nil
}

func (e *flakyAvailabilityEngine) UpdateChunks(_ context.Context, _ map[string]interface{}, newValue map[string]interface{}, _, _ string) error {
	e.updateCalls++
	e.updateValues = append(e.updateValues, newValue)
	if e.failuresLeft > 0 {
		e.failuresLeft--
		return errors.New("document store unavailable")
	}
	return nil
}

// TestWriteDocumentStatusColumnsRefusesAStaleSwitch pins the guard on the row
// write: a switch is only applied to the status it read, so one that raced another
// fails instead of overwriting it - which is what keeps the engine value this
// request wrote from becoming the live one behind a row that says otherwise.
func TestWriteDocumentStatusColumnsRefusesAStaleSwitch(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "report.txt", 0, 0)

	tx := db.Begin()
	if tx.Error != nil {
		t.Fatalf("begin: %v", tx.Error)
	}
	err := writeDocumentStatusColumns(t.Context(), tx, []DocumentStatusChange{{
		DocumentID:     "doc-1",
		Status:         string(entity.StatusInvalid),
		PreviousStatus: string(entity.StatusInvalid), // the row actually holds valid
	}})
	// Rolled back before the row is read: the transaction holds the write lock on
	// the shared in-memory database, and a second connection would wait for it.
	if rollbackErr := tx.Rollback().Error; rollbackErr != nil {
		t.Fatalf("rollback: %v", rollbackErr)
	}
	if err == nil {
		t.Fatalf("a switch that read the wrong status was written, want it refused")
	}

	doc, err := dao.NewDocumentDAO().GetByID(t.Context(), db, "doc-1")
	if err != nil {
		t.Fatalf("reload the document: %v", err)
	}
	if doc.Status == nil || *doc.Status != string(entity.StatusValid) {
		t.Fatalf("status = %v, want the row untouched", doc.Status)
	}
}

// TestRefreshDocumentAvailabilityRetriesUntilTheStoreAnswers pins the retry: a
// store that is briefly unavailable is caught up inside the request, and the
// switch it belongs to can go on to commit.
func TestRefreshDocumentAvailabilityRetriesUntilTheStoreAnswers(t *testing.T) {
	svc := testDocumentService(t)
	store := &flakyAvailabilityEngine{failuresLeft: availabilityRefreshAttempts - 1}
	svc.docEngine = store

	if err := svc.refreshDocumentAvailability(t.Context(), "tenant-1", "kb-1", "doc-retry", 0); err != nil {
		t.Fatalf("refreshDocumentAvailability() error = %v, want the retry to succeed", err)
	}
	if store.updateCalls != availabilityRefreshAttempts {
		t.Fatalf("availability writes = %d, want %d (one per attempt)", store.updateCalls, availabilityRefreshAttempts)
	}
	last := store.updateValues[len(store.updateValues)-1]
	if last["available_int"] != 0 {
		t.Fatalf("available_int = %v, want 0 (the switch's target)", last["available_int"])
	}
}

// TestRefreshDocumentAvailabilityReportsAStoreThatNeverAnswers pins the failure
// side: the error reaches the caller, because the row is written only after this
// succeeds.
func TestRefreshDocumentAvailabilityReportsAStoreThatNeverAnswers(t *testing.T) {
	svc := testDocumentService(t)
	store := &flakyAvailabilityEngine{failuresLeft: availabilityRefreshAttempts}
	svc.docEngine = store

	if err := svc.refreshDocumentAvailability(t.Context(), "tenant-1", "kb-1", "doc-fail", 0); err == nil {
		t.Fatalf("refreshDocumentAvailability() = nil, want the store's error")
	}
	if store.updateCalls != availabilityRefreshAttempts {
		t.Fatalf("availability writes = %d, want %d", store.updateCalls, availabilityRefreshAttempts)
	}
}
