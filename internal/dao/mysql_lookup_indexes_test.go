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

package dao

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type sqlRecorderLogger struct {
	logger.Interface
	queries []string
}

func (l *sqlRecorderLogger) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	sql, _ := fc()
	l.queries = append(l.queries, sql)
	if l.Interface != nil {
		l.Interface.Trace(ctx, begin, fc, err)
	}
}

func openLookupIndexTestDB(t *testing.T, models ...any) (*gorm.DB, *sqlRecorderLogger) {
	t.Helper()
	rec := &sqlRecorderLogger{Interface: testutil.NewDBLogger()}
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: rec})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if len(models) > 0 {
		if err := db.AutoMigrate(models...); err != nil {
			t.Fatalf("automigrate: %v", err)
		}
	}
	return db, rec
}

func explainQueryPlan(t *testing.T, db *gorm.DB, sql string, args ...any) string {
	t.Helper()
	type planRow struct {
		Detail string `gorm:"column:detail"`
	}
	var rows []planRow
	if err := db.Raw("EXPLAIN QUERY PLAN "+sql, args...).Scan(&rows).Error; err != nil {
		t.Fatalf("explain query plan: %v", err)
	}
	parts := make([]string, 0, len(rows))
	for _, r := range rows {
		parts = append(parts, r.Detail)
	}
	return strings.Join(parts, " | ")
}

func TestEnsureDocumentLowerNameIndexAndNameExistsInKB(t *testing.T) {
	db, _ := openLookupIndexTestDB(t, &entity.Document{})

	EnsureDocumentLowerNameIndex(t.Context(), db)
	// Running a second time must be a no-op.
	EnsureDocumentLowerNameIndex(t.Context(), db)

	if !db.Migrator().HasIndex(&entity.Document{}, documentLowerNameIndexName) {
		t.Fatalf("expected index %s to exist after ensureDocumentLowerNameIndex", documentLowerNameIndexName)
	}

	if got := documentLowerNameIndexDDL("mysql"); !strings.Contains(got, "(kb_id, (LOWER(name)))") {
		t.Fatalf("mysql DDL = %q, want functional key part (LOWER(name))", got)
	}
	if got := documentLowerNameIndexDDL("postgres"); !strings.Contains(got, "(kb_id, LOWER(name))") {
		t.Fatalf("postgres DDL = %q, want expression index LOWER(name)", got)
	}

	nameA := "Report_Q4.PDF"
	nameOtherKB := "report_q4.pdf"
	docs := []entity.Document{
		{ID: "doc-1", KbID: "kb-1", ParserID: "naive", ParserConfig: entity.JSONMap{}, Type: "pdf", CreatedBy: "u1", Name: &nameA, Suffix: "pdf"},
		{ID: "doc-2", KbID: "kb-2", ParserID: "naive", ParserConfig: entity.JSONMap{}, Type: "pdf", CreatedBy: "u1", Name: &nameOtherKB, Suffix: "pdf"},
	}
	if err := db.Create(&docs).Error; err != nil {
		t.Fatalf("seed documents: %v", err)
	}

	docDAO := NewDocumentDAO()
	exists, err := docDAO.NameExistsInKB(t.Context(), db, "kb-1", "report_q4.pdf")
	if err != nil || !exists {
		t.Fatalf("NameExistsInKB(kb-1, lowercase) = (%t, %v), want (true, nil)", exists, err)
	}
	exists, err = docDAO.NameExistsInKB(t.Context(), db, "kb-1", "missing.pdf")
	if err != nil || exists {
		t.Fatalf("NameExistsInKB(kb-1, missing) = (%t, %v), want (false, nil)", exists, err)
	}
	exists, err = docDAO.NameExistsInKB(t.Context(), db, "kb-3", "report_q4.pdf")
	if err != nil || exists {
		t.Fatalf("NameExistsInKB(kb-3, other kb) = (%t, %v), want (false, nil)", exists, err)
	}

	plan := explainQueryPlan(t, db, "SELECT 1 FROM document WHERE kb_id = ? AND LOWER(name) = LOWER(?) LIMIT 1", "kb-1", "report_q4.pdf")
	if !strings.Contains(plan, documentLowerNameIndexName) {
		t.Fatalf("expected query plan to use %s, got: %s", documentLowerNameIndexName, plan)
	}
}

func TestLatestEventsByPipelineLogIDsAvoidsGroupedSubquery(t *testing.T) {
	db, rec := openLookupIndexTestDB(t, &entity.IngestionTaskLog{})

	for _, runID := range []string{"run-1", "run-1", "run-2", "run-3"} {
		if err := db.Exec(`INSERT INTO ingestion_task_log
			(task_id, pipeline_log_id, event_type, checkpoint, component, phase, message)
			VALUES (?, ?, ?, '{}', '', 0, ?)`, "task-1", runID, EventTypeMessage, runID).Error; err != nil {
			t.Fatalf("insert event for %s: %v", runID, err)
		}
	}

	rec.queries = nil
	latest, err := NewIngestionTaskLogDAO().LatestEventsByPipelineLogIDs(t.Context(), db, []string{"run-1", "run-2", "missing"})
	if err != nil {
		t.Fatalf("LatestEventsByPipelineLogIDs: %v", err)
	}
	if len(latest) != 2 || latest["run-1"].ID != 2 || latest["run-2"].ID != 3 {
		t.Fatalf("latest = %+v, want run-1=2 and run-2=3", latest)
	}
	if len(rec.queries) != 2 {
		t.Fatalf("expected 2 indexed queries (max-id lookup + PK fetch), got %d: %v", len(rec.queries), rec.queries)
	}
	for _, q := range rec.queries {
		upper := strings.ToUpper(q)
		if strings.Contains(upper, "IN (SELECT") {
			t.Fatalf("query still uses IN (SELECT ...) subquery: %s", q)
		}
	}

	// When no runs match, the second primary-key query must be skipped.
	rec.queries = nil
	empty, err := NewIngestionTaskLogDAO().LatestEventsByPipelineLogIDs(t.Context(), db, []string{"does-not-exist"})
	if err != nil {
		t.Fatalf("LatestEventsByPipelineLogIDs(missing): %v", err)
	}
	if len(empty) != 0 {
		t.Fatalf("expected empty map, got %+v", empty)
	}
	if len(rec.queries) != 1 {
		t.Fatalf("expected 1 query when no runs match, got %d: %v", len(rec.queries), rec.queries)
	}
}

func TestFindAndGetRootFolderUsesIndexedLookupAndLegacyFallback(t *testing.T) {
	db, _ := openLookupIndexTestDB(t, &entity.File{})
	if err := EnsureFileTenantNameIndex(t.Context(), db); err != nil {
		t.Fatalf("EnsureFileTenantNameIndex: %v", err)
	}
	if !db.Migrator().HasIndex(&entity.File{}, fileTenantNameIndexName) {
		t.Fatalf("expected index %s to exist", fileTenantNameIndexName)
	}

	fileDAO := NewFileDAO()

	// Missing root returns ErrRecordNotFound from FindRootFolder and is created by GetRootFolder.
	if _, err := fileDAO.FindRootFolder(t.Context(), db, "tenant-a"); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("FindRootFolder(missing) error = %v, want gorm.ErrRecordNotFound", err)
	}
	rootA, err := fileDAO.GetRootFolder(t.Context(), db, "tenant-a")
	if err != nil {
		t.Fatalf("GetRootFolder(tenant-a): %v", err)
	}
	if rootA.Name != "/" || rootA.ParentID != rootA.ID {
		t.Fatalf("created root = %+v, want name='/' and parent_id=id", rootA)
	}
	foundA, err := fileDAO.FindRootFolder(t.Context(), db, "tenant-a")
	if err != nil || foundA.ID != rootA.ID {
		t.Fatalf("FindRootFolder(tenant-a) = (%+v, %v), want ID=%s", foundA, err, rootA.ID)
	}

	// Legacy root renamed away from '/' must still be found via fallback instead of creating a duplicate root.
	legacyRoot := entity.File{
		ID:        "legacy-root-id",
		ParentID:  "legacy-root-id",
		UserID:    "tenant-b",
		TenantID:  "tenant-b",
		CreatedBy: "tenant-b",
		Name:      "old-root-name",
		Type:      "folder",
	}
	if err := db.Create(&legacyRoot).Error; err != nil {
		t.Fatalf("seed legacy root: %v", err)
	}
	gotLegacy, err := fileDAO.GetRootFolder(t.Context(), db, "tenant-b")
	if err != nil || gotLegacy.ID != legacyRoot.ID {
		t.Fatalf("GetRootFolder(tenant-b legacy) = (%+v, %v), want ID=%s", gotLegacy, err, legacyRoot.ID)
	}
	var count int64
	if err := db.Model(&entity.File{}).Where("tenant_id = ? AND parent_id = id", "tenant-b").Count(&count).Error; err != nil {
		t.Fatalf("count roots: %v", err)
	}
	if count != 1 {
		t.Fatalf("tenant-b root count = %d, want 1 (no duplicate created)", count)
	}

	plan := explainQueryPlan(t, db, "SELECT * FROM file WHERE tenant_id = ? AND name = ? AND parent_id = id LIMIT 1", "tenant-a", "/")
	if !strings.Contains(plan, fileTenantNameIndexName) {
		t.Fatalf("expected query plan to use %s, got: %s", fileTenantNameIndexName, plan)
	}
}
