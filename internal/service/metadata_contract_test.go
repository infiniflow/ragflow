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

package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"

	"gorm.io/gorm"
)

// storedMetadataEngine answers with the metadata of the documents a request names,
// as doc-<index>. A nil entry is a document that is gone.
type storedMetadataEngine struct {
	fakeChatDocEngine
	documents []map[string]any
	err       error
	// incomplete marks every answer as partial.
	incomplete bool
	// onRead runs before a batch is answered, as a write during a check would.
	onRead func()
}

func (*storedMetadataEngine) MetadataStoreExists(context.Context, string) (bool, error) {
	return true, nil
}

func (e *storedMetadataEngine) SearchMetadata(_ context.Context, req *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	if e.err != nil {
		return nil, e.err
	}
	if e.onRead != nil {
		e.onRead()
	}
	ids, _ := req.Filter["id"].([]string)
	var matches []map[string]any
	for i, document := range e.documents {
		id := fmt.Sprintf("doc-%d", i)
		if document != nil && (len(ids) == 0 || slices.Contains(ids, id)) {
			matches = append(matches, map[string]any{"id": id, "meta_fields": document})
		}
	}
	page := matches[min(req.Offset, len(matches)):min(req.Offset+req.Limit, len(matches))]
	return &types.SearchMetadataResult{MetadataRecords: page, Total: int64(len(matches)), Incomplete: e.incomplete}, nil
}

func metadataContractFixture(t *testing.T, fields ...map[string]any) (*MetadataService, *storedMetadataEngine) {
	t.Helper()
	pushServiceDB(t, setupServiceTestDB(t))
	insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-a", fields...)
	engine := &storedMetadataEngine{}
	svc := NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	svc.metadataFieldDAO = dao.NewDatasetMetadataFieldDAO()
	return svc, engine
}

// store puts the documents in the engine and in the document table of kb-1.
func (e *storedMetadataEngine) store(t *testing.T, documents ...map[string]any) {
	t.Helper()
	rows := make([]*entity.Document, len(documents))
	for i := range documents {
		rows[i] = &entity.Document{ID: fmt.Sprintf("doc-%d", i), KbID: "kb-1", ParserID: "naive", ParserConfig: entity.JSONMap{}, Status: sptr("1")}
	}
	if err := dao.DB.CreateInBatches(rows, 100).Error; err != nil {
		t.Fatal(err)
	}
	e.documents = documents
}

func requestCheck(t *testing.T, kbID string) {
	t.Helper()
	if err := dao.NewDatasetMetadataFieldDAO().RequestCheck(t.Context(), dao.DB, kbID); err != nil {
		t.Fatal(err)
	}
}

func queuedChecks(t *testing.T) int {
	t.Helper()
	checks, err := dao.NewDatasetMetadataFieldDAO().ListChecks(t.Context(), dao.DB, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	return len(checks)
}

func fieldTypes(t *testing.T, svc *MetadataService, kbIDs ...string) map[string]MetadataFieldType {
	t.Helper()
	fields, err := svc.GetMetadataFieldTypes(t.Context(), kbIDs)
	if err != nil {
		t.Fatal(err)
	}
	return fields
}

func TestMetadataCheckBackfillsALegacyDataset(t *testing.T) {
	svc, engine := metadataContractFixture(t,
		map[string]any{"key": "published", "type": "time", "time_precision": "month"},
		map[string]any{"key": "unused", "type": "number"})
	// More documents than one page, with the odd values only on the last one.
	var documents []map[string]any
	for range metadataScanPageSize {
		documents = append(documents, map[string]any{
			"author": "alice", "published": "2025-07", "score": 1.5, "mixed": 1.0, "blank": "",
		})
	}
	engine.store(t, append(documents, map[string]any{"mixed": "n/a", "tags": []any{"a"}, "when": "2025-07-31"})...)
	requestCheck(t, "kb-1")

	svc.RunQueuedMetadataChecks(t.Context())

	want := map[string]MetadataFieldType{
		"author":    {Type: "string", ContractMet: true},
		"published": {Type: "time", TimePrecision: "month", ContractMet: true, RangeFilterable: true},
		"score":     {Type: "number", ContractMet: true, RangeFilterable: true},
		"mixed":     {Type: "number"},
		"tags":      {Type: "list", ContractMet: true},
		// A date in an undeclared field stays text, as on its first write.
		"when": {Type: "string", ContractMet: true},
		// Declared, but no document holds it: known, with nothing proven.
		"unused": {Type: "number"},
	}
	got := fieldTypes(t, svc, "kb-1")
	if len(got) != len(want) {
		t.Errorf("fields = %#v, want %d", got, len(want))
	}
	for key, field := range want {
		if got[key] != field {
			t.Errorf("%s = %#v, want %#v", key, got[key], field)
		}
	}
	if queuedChecks(t) != 0 {
		t.Error("the finished check is still queued, so the backfill would run again")
	}
	rows, _ := dao.NewDatasetMetadataFieldDAO().GetTypesByKB(t.Context(), dao.DB, "kb-1", nil)
	if _, ok := rows["unused"]; ok {
		t.Error("a declared field no document holds must not get a row")
	}
}

func TestMetadataCheckMarksFieldsThatBreakTheirContract(t *testing.T) {
	for name, tc := range map[string]struct {
		field map[string]any
		value any
		met   bool
	}{
		"time in the precision":       {map[string]any{"type": "time", "time_precision": "day"}, "2025-07-31", true},
		"time in another precision":   {map[string]any{"type": "time", "time_precision": "day"}, "2025-07", false},
		"time in another spelling":    {map[string]any{"type": "time", "time_precision": "day"}, "2025/07/31", false},
		"number stored as text":       {map[string]any{"type": "number"}, "7", false},
		"value in the enum":           {map[string]any{"type": "string", "enum": []any{"draft", " final "}}, "final", true},
		"padded value":                {map[string]any{"type": "string", "enum": []any{"final"}}, " final ", false},
		"value outside the enum":      {map[string]any{"type": "string", "enum": []any{"final"}}, "archived", false},
		"list item outside the enum":  {map[string]any{"type": "list", "enum": []any{"a"}}, []any{"a", "b"}, false},
		"number outside a closed set": {map[string]any{"type": "number", "enum": []any{"1"}}, 2.0, false},
	} {
		t.Run(name, func(t *testing.T) {
			tc.field["key"] = "field"
			svc, engine := metadataContractFixture(t, tc.field)
			engine.store(t, map[string]any{"field": tc.value})
			requestCheck(t, "kb-1")
			svc.RunQueuedMetadataChecks(t.Context())

			got := fieldTypes(t, svc, "kb-1")["field"]
			ranged := tc.met && tc.field["type"] == "time"
			if got.ContractMet != tc.met || got.RangeFilterable != ranged {
				t.Fatalf("field = %#v, want met=%v range=%v", got, tc.met, ranged)
			}
		})
	}
}

func TestTimeFieldWithoutPrecisionIsNotRangeFilterable(t *testing.T) {
	svc, engine := metadataContractFixture(t, map[string]any{"key": "at", "type": "time"})
	engine.store(t, map[string]any{"at": "2025-07-31"}, map[string]any{"at": "2025-07-31T08:00:00"})
	requestCheck(t, "kb-1")
	svc.RunQueuedMetadataChecks(t.Context())
	if got := fieldTypes(t, svc, "kb-1")["at"]; !got.ContractMet || got.RangeFilterable {
		t.Fatalf("at = %#v, want its values accepted and no range offered", got)
	}
}

func TestMetadataContractChangeMakesTheCheckStale(t *testing.T) {
	svc, engine := metadataContractFixture(t, map[string]any{"key": "status", "type": "string", "enum": []any{"draft", "final"}})
	engine.store(t, map[string]any{"status": "final"})
	requestCheck(t, "kb-1")
	svc.RunQueuedMetadataChecks(t.Context())
	if !fieldTypes(t, svc, "kb-1")["status"].ContractMet {
		t.Fatal("setup: status should meet its contract")
	}
	// Nothing touches the row: the changed declaration alone has to be enough.
	config := entity.JSONMap{"metadata": map[string]any{"metadata": []any{
		map[string]any{"key": "status", "type": "string", "enum": []any{"draft"}},
	}}}
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id = ?", "kb-1").Update("parser_config", config).Error; err != nil {
		t.Fatal(err)
	}
	if fieldTypes(t, svc, "kb-1")["status"].ContractMet {
		t.Fatal("a check against the old enum must not count for the new one")
	}
}

func TestMetadataCheckThatCannotFinishStaysQueued(t *testing.T) {
	svc, engine := metadataContractFixture(t, map[string]any{"key": "year", "type": "number"})
	engine.store(t, map[string]any{"year": 2025.0})
	requestCheck(t, "kb-1")

	engine.err = errors.New("engine down")
	svc.RunQueuedMetadataChecks(t.Context())
	if queuedChecks(t) != 1 || fieldTypes(t, svc, "kb-1")["year"].ContractMet {
		t.Fatal("an unreadable store must leave the check queued and the field unproven")
	}

	// A timeout or a lost shard can hide the value that breaks the contract.
	engine.err, engine.incomplete = nil, true
	svc.RunQueuedMetadataChecks(t.Context())
	if queuedChecks(t) != 1 || fieldTypes(t, svc, "kb-1")["year"].ContractMet {
		t.Fatal("a partial answer must leave the check queued and the field unproven")
	}
	engine.incomplete = false

	// A write that asks for a new check while one runs wins over its result.
	engine.onRead = func() { requestCheck(t, "kb-1") }
	svc.RunQueuedMetadataChecks(t.Context())
	if queuedChecks(t) != 1 || fieldTypes(t, svc, "kb-1")["year"].ContractMet {
		t.Fatal("a renewed request must discard the running check")
	}

	engine.onRead = nil
	svc.RunQueuedMetadataChecks(t.Context())
	if queuedChecks(t) != 0 || !fieldTypes(t, svc, "kb-1")["year"].RangeFilterable {
		t.Fatal("the next run should finish the check")
	}
}

func TestMetadataCheckReadsEveryDocumentWhenOneIsDeleted(t *testing.T) {
	svc, engine := metadataContractFixture(t, map[string]any{"key": "year", "type": "number"})
	documents := make([]map[string]any, metadataScanPageSize+1)
	for i := range documents {
		documents[i] = map[string]any{"year": 2025.0}
	}
	documents[metadataScanPageSize]["year"] = "bad"
	engine.store(t, documents...)
	requestCheck(t, "kb-1")
	// The first document goes away after the first batch, which moves the others up.
	reads := 0
	engine.onRead = func() {
		if reads++; reads == 2 {
			engine.documents[0] = nil
		}
	}

	svc.RunQueuedMetadataChecks(t.Context())
	if reads < 2 {
		t.Fatalf("reads = %d, want the deletion between two batches", reads)
	}
	if fieldTypes(t, svc, "kb-1")["year"].ContractMet {
		t.Fatal("the deletion hid the invalid value of the last document")
	}
}

func TestFieldTypesReadDuringTheEndOfACheckProveNothing(t *testing.T) {
	svc, engine := metadataContractFixture(t, map[string]any{"key": "year", "type": "number"})
	engine.store(t, map[string]any{"year": 2025.0})
	requestCheck(t, "kb-1")
	svc.RunQueuedMetadataChecks(t.Context())
	insertTestKBWithDeclaredMetadata(t, "kb-2", "tenant-a")
	requestCheck(t, "kb-2")
	pending, err := svc.metadataFieldDAO.ListChecks(t.Context(), dao.DB, "", 1)
	if err != nil || len(pending) != 1 {
		t.Fatalf("setup: checks = %v, %v", pending, err)
	}

	// The check of kb-2 finds an invalid value and commits right after the first of
	// the two registry reads.
	done := false
	if err := dao.DB.Callback().Query().After("gorm:query").Register("test:finish_check", func(db *gorm.DB) {
		table := db.Statement.Table
		if done || (table != "dataset_metadata_field" && table != "dataset_metadata_check") {
			return
		}
		done = true
		row := &entity.DatasetMetadataField{KBID: "kb-2", TenantID: "tenant-a", Key: "year", Type: common.MetadataTypeNumber}
		if finished, err := svc.metadataFieldDAO.FinishCheck(t.Context(), dao.DB, pending[0], []*entity.DatasetMetadataField{row}, nil); err != nil || !finished {
			t.Errorf("finish the check: %v, %v", finished, err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = dao.DB.Callback().Query().Remove("test:finish_check") }()

	if got := fieldTypes(t, svc, "kb-1", "kb-2")["year"]; !done || got.ContractMet {
		t.Fatalf("year = %#v (check ended: %v), want nothing proven", got, done)
	}
}

func TestMetadataCheckDropsARequestForADeletedDataset(t *testing.T) {
	svc, _ := metadataContractFixture(t)
	requestCheck(t, "kb-gone")
	svc.RunQueuedMetadataChecks(t.Context())
	if queuedChecks(t) != 0 {
		t.Fatal("a request without a dataset would be retried for ever")
	}
}

func TestContractsAcrossDatasetsMustAgree(t *testing.T) {
	svc, engine := metadataContractFixture(t, map[string]any{"key": "at", "type": "time", "time_precision": "day"})
	insertTestKBWithDeclaredMetadata(t, "kb-2", "tenant-a", map[string]any{"key": "at", "type": "time", "time_precision": "year"})
	insertTestKBWithDeclaredMetadata(t, "kb-3", "tenant-a")
	engine.store(t, map[string]any{"at": "2025-07-31"})
	requestCheck(t, "kb-1")
	svc.RunQueuedMetadataChecks(t.Context())

	if got := fieldTypes(t, svc, "kb-1", "kb-2")["at"]; got.RangeFilterable || got.TimePrecision != "" {
		t.Errorf("two precisions: %#v, want no range and no single precision", got)
	}
	// A checked dataset without the key holds no value of it.
	if got := fieldTypes(t, svc, "kb-1", "kb-3")["at"]; !got.RangeFilterable {
		t.Errorf("a dataset without the field: %#v, want the range kept", got)
	}
	requestCheck(t, "kb-3")
	if got := fieldTypes(t, svc, "kb-1", "kb-3")["at"]; got.ContractMet {
		t.Errorf("an unchecked dataset: %#v, want nothing proven", got)
	}
}

func TestMetadataDocumentsOfKeepsInfinityDocumentsApart(t *testing.T) {
	raw := []byte{}
	for _, document := range []string{`{"year":1}`, `{"year":2}`} {
		raw = append(raw, byte(len(document)), 0, 0, 0)
		raw = append(raw, document...)
	}
	scan := newMetadataContractScan(nil, nil)
	for _, document := range metadataDocumentsOf(map[string]any{"meta_fields": raw}) {
		scan.add(document)
	}
	missing, _, _ := scan.result("kb-1", "tenant-a")
	if len(missing) != 1 || missing[0].Type != common.MetadataTypeNumber || missing[0].VerifiedContract == "" {
		t.Fatalf("rows = %#v, want one number field that meets its contract", missing)
	}
}
