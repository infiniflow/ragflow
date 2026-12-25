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

package observability

import (
	"context"
	"testing"
	"time"

	"ragflow/internal/entity"
)

func TestComputeDurationsHappy(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	enqueue := base
	begin := base.Add(5 * time.Minute)
	end := base.Add(15 * time.Minute)
	wait, parse := ComputeDurations(enqueue, begin, end)
	if wait != 300 {
		t.Errorf("wait_duration_s = %v, want 300", wait)
	}
	if parse != 600 {
		t.Errorf("parse_duration_s = %v, want 600", parse)
	}
}

func TestComputeDurationsClampsSkew(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	enqueue := base.Add(10 * time.Minute)
	begin := base
	end := base.Add(20 * time.Minute)
	wait, parse := ComputeDurations(enqueue, begin, end)
	if wait < 0 {
		t.Errorf("wait_duration_s = %v, want >= 0 (clock skew must clamp)", wait)
	}
	if parse != 1200 {
		t.Errorf("parse_duration_s = %v, want 1200", parse)
	}
}

func TestComputeDurationsClampsEndBeforeBegin(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	enqueue := base
	begin := base.Add(10 * time.Minute)
	end := base.Add(5 * time.Minute)
	wait, parse := ComputeDurations(enqueue, begin, end)
	if wait != 600 {
		t.Errorf("wait_duration_s = %v, want 600", wait)
	}
	if parse < 0 {
		t.Errorf("parse_duration_s = %v, want >= 0", parse)
	}
}

// TestComputeDurationsZeroBeginYieldsZeroParse guards against a real failure
// mode: when the worker-claim time is unknown (e.g. the document lookup failed
// and claimTime returned nil), BeginTime is the zero time while EndTime was
// still derived from ProcessBeginAt + ProcessDuration. Without a begin.IsZero()
// guard, parse would be end - year-0001 ≈ 9.2e9 seconds. A missing begin means
// no parse window, so parse (and wait) must clamp to 0.
func TestComputeDurationsZeroBeginYieldsZeroParse(t *testing.T) {
	enqueue := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := enqueue.Add(10 * time.Minute)
	wait, parse := ComputeDurations(enqueue, time.Time{}, end)
	if wait != 0 {
		t.Errorf("wait_duration_s = %v, want 0 for zero begin", wait)
	}
	if parse != 0 {
		t.Errorf("parse_duration_s = %v, want 0 for zero begin (must not report a huge duration)", parse)
	}
}

func ptrStr(s string) *string        { return &s }
func ptrTime(t time.Time) *time.Time { return &t }
func ptrInt(i int) *int              { return &i }

func TestBuildIngestLogHappy(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	task := &entity.IngestionTask{
		ID:         "task-1",
		DocumentID: "doc-1",
		DatasetID:  "kb-1",
		UserID:     "user-1",
	}
	doc := &entity.Document{
		Name:           ptrStr("report.pdf"),
		Suffix:         "pdf",
		Type:           "pdf",
		Size:           12345,
		ParserID:       "pdf",
		CreateDate:     ptrTime(now.Add(-time.Hour)),
		ProcessBeginAt: ptrTime(now.Add(2 * time.Minute)),
	}
	run := &entity.PipelineOperationLog{
		RunCount:        ptrInt(1),
		TenantID:        "tenant-1",
		Progress:        1,
		CreateDate:      ptrTime(now),
		ProcessBeginAt:  ptrTime(now.Add(2 * time.Minute)),
		ProcessDuration: 600,
	}
	log := BuildIngestLog(context.Background(), task, doc, run, "task", "COMPLETED", "")

	if log.TaskID != "task-1" {
		t.Errorf("TaskID = %q, want task-1", log.TaskID)
	}
	if log.DocID != "doc-1" {
		t.Errorf("DocID = %q, want doc-1", log.DocID)
	}
	if log.DatasetID != "kb-1" {
		t.Errorf("DatasetID = %q, want kb-1", log.DatasetID)
	}
	if log.Filename != "report.pdf" {
		t.Errorf("Filename = %q, want report.pdf", log.Filename)
	}
	if log.FileType != "pdf" {
		t.Errorf("FileType = %q, want pdf", log.FileType)
	}
	if log.FileSize != 12345 {
		t.Errorf("FileSize = %d, want 12345", log.FileSize)
	}
	if log.ParserID != "pdf" {
		t.Errorf("ParserID = %q, want pdf", log.ParserID)
	}
	if log.EventType != "task" {
		t.Errorf("EventType = %q, want task", log.EventType)
	}
	if log.Status != "COMPLETED" {
		t.Errorf("Status = %q, want COMPLETED", log.Status)
	}
	if log.RunCount != 1 {
		t.Errorf("RunCount = %d, want 1", log.RunCount)
	}
	if log.TenantID != "tenant-1" {
		t.Errorf("TenantID = %q, want tenant-1", log.TenantID)
	}
	if log.WaitDurationS <= 0 {
		t.Errorf("WaitDurationS = %v, want > 0 (claim after enqueue)", log.WaitDurationS)
	}
	if log.ParseDurationS <= 0 {
		t.Errorf("ParseDurationS = %v, want > 0", log.ParseDurationS)
	}
}

func TestBuildIngestLogCreatedSkipsClaimTime(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	task := &entity.IngestionTask{ID: "task-1", DocumentID: "doc-1", DatasetID: "kb-1", UserID: "user-1"}
	doc := &entity.Document{
		Name:           ptrStr("report"),
		Suffix:         ".pdf",
		Type:           "pdf",
		Size:           10,
		ParserID:       "pdf",
		ProcessBeginAt: ptrTime(now.Add(2 * time.Minute)),
	}
	run := &entity.PipelineOperationLog{RunCount: ptrInt(1), CreateDate: ptrTime(now)}
	log := BuildIngestLog(context.Background(), task, doc, run, "task", "CREATED", "")
	if !log.BeginTime.IsZero() {
		t.Errorf("created event BeginTime = %v, want zero", log.BeginTime)
	}
}

func TestBuildIngestLogFailedCarriesErrorInfo(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	task := &entity.IngestionTask{ID: "task-1", DocumentID: "doc-1", DatasetID: "kb-1", UserID: "user-1"}
	doc := &entity.Document{Name: ptrStr("docname"), Suffix: ".pdf", Type: "pdf", Size: 10, ParserID: "pdf"}
	run := &entity.PipelineOperationLog{RunCount: ptrInt(1), CreateDate: ptrTime(now)}
	log := BuildIngestLog(context.Background(), task, doc, run, "task", "FAILED", "boom")
	if log.ErrorInfo != "boom" {
		t.Errorf("ErrorInfo = %q, want boom", log.ErrorInfo)
	}
}
