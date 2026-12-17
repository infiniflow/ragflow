package dataset

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func TestFindDatasetCandidates(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	const a = "123e4567e89b12d3a456426614174000"
	const b = "223e4567e89b12d3a456426614174000"
	const hidden = "323e4567e89b12d3a456426614174000"
	for _, id := range []string{a, b, hidden} {
		owner := "alice"
		if id == hidden {
			owner = "bob"
		}
		insertAggregateTagsKB(t, id, owner, string(entity.TenantPermissionMe), "", 1)
	}
	if err := dao.DB.Model(&entity.Knowledgebase{}).Where("id IN ?", []string{a, hidden}).Update("description", "差旅制度").Error; err != nil {
		t.Fatal(err)
	}
	insertAggregateTagsDoc(t, "doc-001", b, "file1")
	insertAggregateTagsDoc(t, "doc-002", b, "file1")
	insertAggregateTagsDoc(t, "doc-003", hidden, "file2")
	calls := 0
	ds := testDatasetServiceForAggregateTags(t, func(ctx context.Context, file, tenant string) (map[string]int, error) {
		calls++
		if file != "file1" || tenant != "alice" {
			t.Fatalf("foreign tag file %s %s", file, tenant)
		}
		return map[string]int{"差旅申请": 1}, nil
	})
	ctx := withDatasetTestContext(t.Context(), "alice", "alice")
	rows, partial, err := ds.FindDatasetCandidates(ctx, []string{"差旅", "隐藏"})
	if err != nil || partial || len(rows) != 2 || rows[0]["id"] != a || rows[1]["id"] != b || len(rows[1]["tags"].([]string)) != 1 || calls != 1 {
		t.Fatalf("rows=%v partial=%v calls=%d err=%v", rows, partial, calls, err)
	}
	rows, _, err = ds.FindDatasetCandidates(ctx, []string{"doc-00"})
	if err != nil || len(rows) != 1 || rows[0]["id"] != b || len(rows[0]["documents"].([]string)) != 1 {
		t.Fatalf("readable titles: %v %v", rows, err)
	}
	rows, _, err = ds.FindDatasetCandidates(ctx, []string{"%", "_", "!"})
	if err != nil || len(rows) != 0 {
		t.Fatalf("wildcards: %v %v", rows, err)
	}
	if _, _, err = ds.FindDatasetCandidates(t.Context(), []string{"差旅"}); err == nil {
		t.Fatal("unauthenticated discovery")
	}
}

func TestFindDatasetCandidatesScansPastUnreadableDocuments(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	const datasetID = "423e4567e89b12d3a456426614174000"
	insertAggregateTagsKB(t, datasetID, "alice", string(entity.TenantPermissionMe), "", 1)
	docs := make([]entity.Document, 0, 513)
	for i := 0; i < 512; i++ {
		id := fmt.Sprintf("doc-%04d", i)
		docs = append(docs, entity.Document{
			ID:           id,
			KbID:         datasetID,
			Name:         sptr("needle hidden " + id),
			UserID:       "bob",
			CreatedBy:    "bob",
			ParserConfig: entity.JSONMap{},
			Status:       sptr(string(entity.StatusValid)),
		})
	}
	docs = append(docs, entity.Document{
		ID:           "doc-9999",
		KbID:         datasetID,
		Name:         sptr("needle readable"),
		UserID:       "alice",
		CreatedBy:    "alice",
		ParserConfig: entity.JSONMap{},
		Status:       sptr(string(entity.StatusValid)),
	})
	if err := dao.DB.CreateInBatches(docs, 200).Error; err != nil {
		t.Fatalf("insert test documents: %v", err)
	}
	ds := testDatasetServiceForAggregateTags(t, func(context.Context, string, string) (map[string]int, error) {
		return nil, nil
	})
	ctx := withDatasetTestContext(t.Context(), "alice", "alice")
	rows, partial, err := ds.FindDatasetCandidates(ctx, []string{"needle"})
	if err != nil || partial || len(rows) != 1 || rows[0]["id"] != datasetID ||
		!slices.Contains(rows[0]["documents"].([]string), "needle") {
		t.Fatalf("rows=%v partial=%v err=%v", rows, partial, err)
	}
}

func TestFindDatasetCandidatesSkipsBrokenTagSources(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	const broken = "523e4567e89b12d3a456426614174000"
	const healthy = "623e4567e89b12d3a456426614174000"
	for _, id := range []string{broken, healthy} {
		insertAggregateTagsKB(t, id, "alice", string(entity.TenantPermissionMe), "", 1)
	}
	insertAggregateTagsDoc(t, "doc-broken", broken, "broken-file")
	insertAggregateTagsDoc(t, "doc-healthy", healthy, "healthy-file")
	ds := testDatasetServiceForAggregateTags(t, func(context.Context, string, string) (map[string]int, error) {
		return nil, errors.New("tag storage unavailable")
	})
	ctx := withDatasetTestContext(t.Context(), "alice", "alice")
	rows, partial, err := ds.FindDatasetCandidates(ctx, []string{"差旅"})
	if err != nil || !partial || len(rows) != 0 {
		t.Fatalf("broken sources must not abort discovery: rows=%v partial=%v err=%v", rows, partial, err)
	}
	ds = testDatasetServiceForAggregateTags(t, func(_ context.Context, file, tenant string) (map[string]int, error) {
		if file == "broken-file" {
			return nil, errors.New("tag storage unavailable")
		}
		if file != "healthy-file" || tenant != "alice" {
			t.Fatalf("foreign tag file %s %s", file, tenant)
		}
		return map[string]int{"差旅申请": 1}, nil
	})
	rows, partial, err = ds.FindDatasetCandidates(ctx, []string{"差旅"})
	if err != nil || !partial || len(rows) != 1 || rows[0]["id"] != healthy || len(rows[0]["tags"].([]string)) != 1 {
		t.Fatalf("healthy source hidden by broken one: rows=%v partial=%v err=%v", rows, partial, err)
	}
}
