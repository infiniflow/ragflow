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

// TestBuildIngestLogDerivesEndTimeFromBeginAndDuration covers the requirement
// that process_end_at need not be persisted: the authoritative end time is
// recovered from ProcessBeginAt + ProcessDuration.
func TestBuildIngestLogDerivesEndTimeFromBeginAndDuration(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	begin := base.Add(10 * time.Second)
	duration := 30.0
	run := &entity.PipelineOperationLog{
		RunCount:        ptrInt(1),
		CreateDate:      ptrTime(base),
		ProcessBeginAt:  ptrTime(begin),
		ProcessDuration: duration,
	}
	task := &entity.IngestionTask{ID: "task-1"}
	doc := &entity.Document{Name: ptrStr("d"), CreateDate: ptrTime(base)}

	ev := BuildIngestLog(context.Background(), task, doc, run, "task", "COMPLETED", "")
	want := begin.Add(time.Duration(duration * float64(time.Second)))
	if !ev.EndTime.Equal(want) {
		t.Fatalf("EndTime = %v, want %v (ProcessBeginAt + ProcessDuration)", ev.EndTime, want)
	}
}

// TestBuildIngestLogZeroDurationFallsBackToEventTime guards against a naive
// "always derive end from begin" bug: when ProcessDuration is 0 (run not yet processed),
// EndTime must NOT collapse to ProcessBeginAt, and instead fall back to the transition
// EventTime for a terminal event.
func TestBuildIngestLogZeroDurationFallsBackToEventTime(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	begin := base.Add(10 * time.Second)
	run := &entity.PipelineOperationLog{
		RunCount:        ptrInt(1),
		CreateDate:      ptrTime(base),
		ProcessBeginAt:  ptrTime(begin),
		ProcessDuration: 0, // not yet processed
	}
	task := &entity.IngestionTask{ID: "task-1"}
	doc := &entity.Document{Name: ptrStr("d"), CreateDate: ptrTime(base), ProcessBeginAt: ptrTime(begin)}

	ev := BuildIngestLog(context.Background(), task, doc, run, "task", "COMPLETED", "")
	if !ev.EndTime.Equal(ev.EventTime) {
		t.Fatalf("EndTime = %v, want EventTime %v (duration 0 fallback)", ev.EndTime, ev.EventTime)
	}
}
