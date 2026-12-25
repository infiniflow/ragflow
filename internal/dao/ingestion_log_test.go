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
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/testutil"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestListEventsPageByPipelineLogIDUsesStableKeysets(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.IngestionTaskLog{}); err != nil {
		t.Fatalf("migrate event table: %v", err)
	}
	for i := 1; i <= 5; i++ {
		if err := db.Exec(`INSERT INTO ingestion_task_log
			(task_id, pipeline_log_id, event_type, checkpoint, component, phase, message)
			VALUES (?, ?, ?, '{}', '', 0, ?)`, "task-1", "run-1", EventTypeMessage, "event").Error; err != nil {
			t.Fatalf("insert event %d: %v", i, err)
		}
	}

	page, err := NewIngestionTaskLogDAO().ListEventsPageByPipelineLogID(t.Context(), db, "run-1", 2, nil, nil)
	if err != nil {
		t.Fatalf("list first page: %v", err)
	}
	assertEventIDs(t, page.Events, 4, 5)
	if !page.HasMoreBefore || page.HasMoreAfter {
		t.Fatalf("first page flags = before:%t after:%t, want true/false", page.HasMoreBefore, page.HasMoreAfter)
	}

	afterID := 2
	page, err = NewIngestionTaskLogDAO().ListEventsPageByPipelineLogID(t.Context(), db, "run-1", 2, &afterID, nil)
	if err != nil {
		t.Fatalf("list after page: %v", err)
	}
	assertEventIDs(t, page.Events, 3, 4)
	if !page.HasMoreBefore || !page.HasMoreAfter {
		t.Fatalf("after page flags = before:%t after:%t, want true/true", page.HasMoreBefore, page.HasMoreAfter)
	}

	beforeID := 4
	page, err = NewIngestionTaskLogDAO().ListEventsPageByPipelineLogID(t.Context(), db, "run-1", 2, nil, &beforeID)
	if err != nil {
		t.Fatalf("list before page: %v", err)
	}
	assertEventIDs(t, page.Events, 2, 3)
	if !page.HasMoreBefore || !page.HasMoreAfter {
		t.Fatalf("before page flags = before:%t after:%t, want true/true", page.HasMoreBefore, page.HasMoreAfter)
	}

	deletedCursor := 99
	page, err = NewIngestionTaskLogDAO().ListEventsPageByPipelineLogID(t.Context(), db, "run-1", 2, &deletedCursor, nil)
	if err != nil {
		t.Fatalf("list with missing cursor: %v", err)
	}
	if len(page.Events) != 0 || !page.HasMoreBefore || page.HasMoreAfter {
		t.Fatalf("missing-cursor page = %+v, want empty with only older history", page)
	}
}

func TestLatestEventsByPipelineLogIDsReturnsOneRealRowPerRun(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.IngestionTaskLog{}); err != nil {
		t.Fatalf("migrate event table: %v", err)
	}
	for _, runID := range []string{"run-1", "run-1", "run-2"} {
		if err := db.Exec(`INSERT INTO ingestion_task_log
			(task_id, pipeline_log_id, event_type, checkpoint, component, phase, message)
			VALUES (?, ?, ?, '{}', '', 0, ?)`, "task-1", runID, EventTypeMessage, runID).Error; err != nil {
			t.Fatalf("insert event for %s: %v", runID, err)
		}
	}

	latest, err := NewIngestionTaskLogDAO().LatestEventsByPipelineLogIDs(t.Context(), db, []string{"run-1", "run-2", "missing"})
	if err != nil {
		t.Fatalf("LatestEventsByPipelineLogIDs: %v", err)
	}
	if len(latest) != 2 || latest["run-1"] == nil || latest["run-1"].ID != 2 || latest["run-2"] == nil || latest["run-2"].ID != 3 {
		t.Fatalf("latest events = %+v, want IDs run-1=2 run-2=3", latest)
	}
}

func assertEventIDs(t *testing.T, events []*entity.IngestionTaskLog, want ...int) {
	t.Helper()
	if len(events) != len(want) {
		t.Fatalf("event count = %d, want %d (%v)", len(events), len(want), want)
	}
	for i, event := range events {
		if event.ID != want[i] {
			t.Fatalf("event id at %d = %d, want %d", i, event.ID, want[i])
		}
	}
}

func TestAggregateProgressByPipelineLogIDIgnoresMessagesAndOtherRuns(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: testutil.NewDBLogger()})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := db.AutoMigrate(&entity.IngestionTaskLog{}); err != nil {
		t.Fatalf("migrate event table: %v", err)
	}
	runOne := "run-1"
	runTwo := "run-2"
	events := []struct {
		pipelineLogID string
		eventType     int
		component     string
		phase         int
		message       string
	}{
		{runOne, EventTypeLifecycle, "Parser", 1, ""},
		{runOne, EventTypeMessage, "Parser", 0, "parser detail"},
		{runOne, EventTypeLifecycle, "Chunker", 0, ""},
		{runTwo, EventTypeLifecycle, "Parser", 1, ""},
	}
	for _, event := range events {
		if err := db.Exec(`INSERT INTO ingestion_task_log
			(task_id, pipeline_log_id, event_type, checkpoint, component, phase, message)
			VALUES (?, ?, ?, '{}', ?, ?, ?)`, "task-1", event.pipelineLogID, event.eventType, event.component, event.phase, event.message).Error; err != nil {
			t.Fatalf("create event: %v", err)
		}
	}

	progress, err := NewIngestionTaskLogDAO().AggregateProgressByPipelineLogID(t.Context(), db, runOne, 2)
	if err != nil {
		t.Fatalf("aggregate progress: %v", err)
	}
	if progress.Done != 1 || progress.Running != 1 || progress.Failed != 0 || progress.Percent != 50 {
		t.Fatalf("progress = %+v, want Done=1 Running=1 Failed=0 Percent=50", progress)
	}
}

func TestAggregateProgressByPipelineLogIDUsesSingleDerivedJoin(t *testing.T) {
	db, rec := openLookupIndexTestDB(t, &entity.IngestionTaskLog{})
	for _, ev := range []struct {
		component string
		phase     int
	}{
		{"Parser", 0},
		{"Parser", 1},
		{"Chunker", 0},
		{"Chunker", 2},
	} {
		if err := db.Exec(`INSERT INTO ingestion_task_log
			(task_id, pipeline_log_id, event_type, checkpoint, component, phase, message)
			VALUES (?, ?, ?, '{}', ?, ?, '')`, "task-1", "run-1", EventTypeLifecycle, ev.component, ev.phase).Error; err != nil {
			t.Fatalf("insert lifecycle event: %v", err)
		}
	}

	rec.queries = nil
	progress, err := NewIngestionTaskLogDAO().AggregateProgressByPipelineLogID(t.Context(), db, "run-1", 2)
	if err != nil {
		t.Fatalf("AggregateProgressByPipelineLogID: %v", err)
	}
	if progress.Done != 1 || progress.Failed != 1 || progress.Running != 0 || progress.Percent != 50 {
		t.Fatalf("progress = %+v, want Done=1 Failed=1 Running=0 Percent=50", progress)
	}
	if len(rec.queries) != 1 {
		t.Fatalf("expected 1 single-snapshot query, got %d: %v", len(rec.queries), rec.queries)
	}
	upper := strings.ToUpper(rec.queries[0])
	if strings.Contains(upper, " IN (SELECT") {
		t.Fatalf("query still uses IN (SELECT ...) subquery: %s", rec.queries[0])
	}
	if !strings.Contains(upper, "INNER JOIN (") || !strings.Contains(upper, "MAX(ID)") {
		t.Fatalf("expected derived-table INNER JOIN with MAX(id), got: %s", rec.queries[0])
	}

	plan := explainQueryPlan(t, db, `SELECT ingestion_task_log.phase
		FROM ingestion_task_log
		INNER JOIN (
			SELECT MAX(id) AS id FROM ingestion_task_log WHERE pipeline_log_id = ? AND event_type = ? AND component <> '' GROUP BY component
		) AS latest ON ingestion_task_log.id = latest.id`, "run-1", EventTypeLifecycle)
	if !strings.Contains(plan, "idx_ingestion_task_log_pipeline_id") {
		t.Fatalf("expected query plan to use idx_ingestion_task_log_pipeline_id, got: %s", plan)
	}
}
