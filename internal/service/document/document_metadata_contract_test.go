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
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
)

func contractFixture(t *testing.T, stored map[string]any) (*DocumentService, *metadataDocEngine, context.Context) {
	t.Helper()
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKBWithDeclaredMetadata(t, "kb-1", "tenant-1",
		map[string]any{"key": "status", "type": "string", "enum": []any{"draft", " final "}},
		map[string]any{"key": "published", "type": "time", "time_precision": "month"},
		map[string]any{"key": "tags", "type": "list", "enum": []any{"a", "b"}},
	)
	insertNamedTestDoc(t, "doc-1", "kb-1", "doc1.txt", 0, 0)
	engine := newMetadataDocEngine(map[string]map[string]any{"doc-1": stored}, map[string]string{"doc-1": "kb-1"})
	svc := testDocumentService(t)
	svc.docEngine = engine
	svc.metadataSvc = service.NewMetadataServiceForTest(dao.NewKnowledgebaseDAO(), engine)
	return svc, engine, documentTestContext(t.Context())
}

func batchUpdate(ctx context.Context, svc *DocumentService, updates ...MetadataUpdate) (common.ErrorCode, error) {
	_, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{DocumentIDs: []string{"doc-1"}}, updates, nil)
	return code, err
}

func contractRow(t *testing.T, key string) entity.DatasetMetadataField {
	t.Helper()
	var row entity.DatasetMetadataField
	if err := dao.DB.Take(&row, "kb_id = ? AND metadata_key = ?", "kb-1", key).Error; err != nil {
		t.Fatalf("read the row of %s: %v", key, err)
	}
	return row
}

func checkQueued(t *testing.T) bool {
	t.Helper()
	pending, err := dao.NewDatasetMetadataFieldDAO().PendingChecks(t.Context(), dao.DB, []string{"kb-1"})
	if err != nil {
		t.Fatal(err)
	}
	return pending["kb-1"]
}

// markVerified stands in for a finished check of the current contracts.
func markVerified(t *testing.T, keys ...string) {
	t.Helper()
	kb, err := dao.NewKnowledgebaseDAO().GetByID(t.Context(), dao.DB, "kb-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		if err := dao.DB.Model(&entity.DatasetMetadataField{}).Where("kb_id = ? AND metadata_key = ?", "kb-1", key).
			Update("verified_contract", common.DeclaredMetadataContracts(kb.ParserConfig)[key].Fingerprint()).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := dao.DB.Where("1 = 1").Delete(&entity.DatasetMetadataCheck{}).Error; err != nil {
		t.Fatal(err)
	}
}

func TestManualUpdateFollowsTheContract(t *testing.T) {
	svc, engine, ctx := contractFixture(t, map[string]any{"author": "alice"})
	if code, err := batchUpdate(ctx, svc,
		MetadataUpdate{Key: "status", Value: " FINAL "},
		MetadataUpdate{Key: "published", Value: "2025/07/31", ValueType: "time"},
	); err != nil {
		t.Fatalf("code=%v err=%v", code, err)
	}
	stored := engine.records["doc-1"]
	if stored["status"] != "final" || stored["published"] != "2025-07" {
		t.Fatalf("stored = %#v, want the declared spelling and precision", stored)
	}
	if row := contractRow(t, "published"); row.TimePrecision != "month" || row.VerifiedContract != "" {
		t.Fatalf("row = %#v, want the precision recorded and the values unproven", row)
	}
	if !checkQueued(t) {
		t.Fatal("a new field must have its stored values checked")
	}

	for _, tc := range []struct {
		update MetadataUpdate
		want   string
	}{
		{MetadataUpdate{Key: "status", Value: "archived"}, "defined values"},
		{MetadataUpdate{Key: "tags", Value: []any{"a", "z"}}, "defined values"},
		{MetadataUpdate{Key: "published", Value: "2025", ValueType: "time"}, "month precision"},
	} {
		code, err := batchUpdate(ctx, svc, tc.update)
		if code != common.CodeDataError || err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%#v: code=%v err=%v, want a data error about %q", tc.update, code, err, tc.want)
		}
	}
	if !reflect.DeepEqual(engine.records["doc-1"], stored) {
		t.Fatalf("a refused update changed the document: %#v", engine.records["doc-1"])
	}
}

func TestDocumentSaveKeepsAnUnchangedLegacyValue(t *testing.T) {
	// A client reads the metadata, changes one field and sends everything back. A
	// value that is older than the enum must not make that edit fail.
	svc, engine, ctx := contractFixture(t, map[string]any{"status": "archived", "author": "alice"})
	save := func(meta map[string]any) (common.ErrorCode, error) {
		_, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1",
			&UpdateDatasetDocumentRequest{MetaFields: meta}, map[string]bool{"meta_fields": true})
		return code, err
	}
	if code, err := save(map[string]any{"status": "archived", "author": "bob"}); err != nil {
		t.Fatalf("code=%v err=%v", code, err)
	}
	if got := engine.records["doc-1"]; got["status"] != "archived" || got["author"] != "bob" {
		t.Fatalf("stored = %#v", got)
	}
	if contractRow(t, "status").VerifiedContract != "" {
		t.Fatal("the kept value must leave the field unproven")
	}
	if code, err := save(map[string]any{"status": "deleted"}); code != common.CodeDataError || err == nil {
		t.Fatalf("a new value outside the enum: code=%v err=%v, want a data error", code, err)
	}
}

func TestProducedMetadataDropsWhatTheContractRefuses(t *testing.T) {
	svc, _, ctx := contractFixture(t, map[string]any{})
	got := svc.ConformProducedMetadata(ctx, "kb-1", map[string]any{
		"status": "archived", "published": "2025-07-31T08:00:00Z", "tags": []any{"a", "z"}, "extra": "kept",
	})
	want := map[string]any{"published": "2025-07", "tags": []any{"a"}, "extra": "kept"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestProducedListsKeepTheirValidItems(t *testing.T) {
	svc, _, ctx := contractFixture(t, map[string]any{})
	got := svc.ConformProducedMetadata(ctx, "kb-1", map[string]any{
		"tags": []any{"a", nil, "b"}, "extra": []any{"x", nil}, "objects": []any{"a", nil, map[string]any{"x": 1}},
	})
	want := map[string]any{"tags": []any{"a", "b"}, "extra": []any{"x"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestSyncTreatsARefusedValueAsNotSent(t *testing.T) {
	svc, engine, ctx := contractFixture(t, map[string]any{"status": "final", "author": "alice"})
	doc, err := svc.documentDAO.GetByID(ctx, dao.DB, "doc-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.storeSyncedDocumentMetadata(ctx, doc, map[string]any{"status": "archived"}, "tenant-1"); err != nil {
		t.Fatal(err)
	}
	if got := engine.records["doc-1"]; got["status"] != "final" || got["author"] != "alice" {
		t.Fatalf("stored = %#v, want a sync without a usable value to change nothing", got)
	}
	if err := svc.storeSyncedDocumentMetadata(ctx, doc, map[string]any{"status": "archived", "author": "bob"}, "tenant-1"); err != nil {
		t.Fatal(err)
	}
	if got := engine.records["doc-1"]; !reflect.DeepEqual(got, map[string]any{"author": "bob"}) {
		t.Fatalf("stored = %#v, want the synced metadata without the refused field", got)
	}
}

// A batch writes the complete metadata of a document, so it can bring back an
// invalid value of a field it does not edit.
func TestBatchUpdateReviewsEveryWrittenValue(t *testing.T) {
	svc, engine, ctx := contractFixture(t, map[string]any{"published": "2025", "author": "alice"})
	insertNamedTestDoc(t, "doc-2", "kb-1", "doc2.txt", 0, 0)
	engine.records["doc-2"], engine.docKBs["doc-2"] = map[string]any{"published": "2025-07"}, "kb-1"
	if err := svc.RecordMetadataFieldTypes(ctx, "kb-1", "tenant-1", map[string]any{"published": "2025-07", "author": "alice"}); err != nil {
		t.Fatal(err)
	}
	edit := func(author string) {
		t.Helper()
		if _, code, err := svc.BatchUpdateDocumentMetadatas(ctx, "kb-1", &MetadataSelector{DocumentIDs: []string{"doc-1", "doc-2"}},
			[]MetadataUpdate{{Key: "author", Value: author}}, nil); err != nil {
			t.Fatalf("code=%v err=%v", code, err)
		}
	}
	// The field counts as met, as after a repair that this batch overwrites.
	markVerified(t, "published")
	edit("bob")
	if contractRow(t, "published").VerifiedContract != "" || !checkQueued(t) {
		t.Fatal("a restored invalid value must withdraw the result and queue a check")
	}

	// Nothing is left to withdraw, so the old value must not cost a scan per edit.
	contract := common.MetadataFieldContract{Type: common.MetadataTypeString}
	if err := dao.DB.Model(&entity.DatasetMetadataField{}).Where("metadata_key = ?", "author").Update("verified_contract", contract.Fingerprint()).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Where("1 = 1").Delete(&entity.DatasetMetadataCheck{}).Error; err != nil {
		t.Fatal(err)
	}
	edit("carol")
	if checkQueued(t) {
		t.Fatal("an unedited value that is known to be invalid must not queue a check")
	}
	// A check that is already queued or running may have read the document before.
	requestedToken := func() string {
		checks, err := dao.NewDatasetMetadataFieldDAO().ListChecks(ctx, dao.DB, "", 1)
		if err != nil || len(checks) != 1 {
			t.Fatalf("checks = %v, %v", checks, err)
		}
		return checks[0].Token
	}
	if err := dao.NewDatasetMetadataFieldDAO().RequestCheck(ctx, dao.DB, "kb-1"); err != nil {
		t.Fatal(err)
	}
	token := requestedToken()
	edit("dave")
	if requestedToken() == token {
		t.Fatal("a pending check must start over after an invalid value was written")
	}
}

func TestWritesKeepTheCheckResultTrue(t *testing.T) {
	svc, _, ctx := contractFixture(t, map[string]any{"status": "final"})
	if err := svc.RecordMetadataFieldTypes(ctx, "kb-1", "tenant-1", map[string]any{"status": "final"}); err != nil {
		t.Fatal(err)
	}
	markVerified(t, "status")

	if err := svc.RecordMetadataFieldTypes(ctx, "kb-1", "tenant-1", map[string]any{"status": "draft"}); err != nil {
		t.Fatal(err)
	}
	if contractRow(t, "status").VerifiedContract == "" || checkQueued(t) {
		t.Fatal("a value inside the contract must not cost a scan of the dataset")
	}

	// A run that started before the enum changed can still store an old value.
	if err := svc.RecordMetadataFieldTypes(ctx, "kb-1", "tenant-1", map[string]any{"status": "archived"}); err != nil {
		t.Fatal(err)
	}
	if contractRow(t, "status").VerifiedContract != "" || !checkQueued(t) {
		t.Fatal("a value outside the contract must withdraw the result and queue a check")
	}

	// The edit that repairs the field asks for the check that notices it.
	if err := dao.DB.Where("1 = 1").Delete(&entity.DatasetMetadataCheck{}).Error; err != nil {
		t.Fatal(err)
	}
	if code, err := batchUpdate(ctx, svc, MetadataUpdate{Key: "status", Value: "draft"}); err != nil {
		t.Fatalf("code=%v err=%v", code, err)
	}
	if !checkQueued(t) {
		t.Fatal("an edit of an unproven field must queue a check")
	}
}
