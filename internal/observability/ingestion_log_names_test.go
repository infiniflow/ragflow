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

	"ragflow/internal/entity"
)

// TestBuildIngestLogPropagatesUserAndTenantName asserts the caller-supplied
// display names are carried onto the event verbatim. This keeps the OSS
// IngestionLog / BuildIngestLog contract aligned with the EE build, which
// resolves the names from the user/tenant DAOs before emitting. The names ride
// on the context, not positional params.
func TestBuildIngestLogPropagatesUserAndTenantName(t *testing.T) {
	task := &entity.IngestionTask{ID: "t", DocumentID: "d", DatasetID: "kb", UserID: "u1"}
	doc := &entity.Document{Name: ptrStr("r"), Suffix: ".pdf", Type: "pdf", Size: 10, ParserID: "pdf"}
	run := &entity.PipelineOperationLog{RunCount: ptrInt(1), TenantID: "tenant-1"}

	ctx := WithIngestIdentity(context.Background(), IngestIdentity{UserName: "alice", TenantName: "Acme Corp"})
	ev := BuildIngestLog(ctx, task, doc, run, "task", "COMPLETED", "")

	if ev.UserName != "alice" {
		t.Errorf("UserName = %q, want %q", ev.UserName, "alice")
	}
	if ev.TenantName != "Acme Corp" {
		t.Errorf("TenantName = %q, want %q", ev.TenantName, "Acme Corp")
	}
	if ev.UserID != "u1" {
		t.Errorf("UserID = %q, want u1", ev.UserID)
	}
	if ev.TenantID != "tenant-1" {
		t.Errorf("TenantID = %q, want tenant-1", ev.TenantID)
	}
}

// TestBuildIngestLogEmptyNamesStaysEmpty verifies that empty display names do
// not corrupt the event (the EE-side best-effort resolution may yield "").
func TestBuildIngestLogEmptyNamesStaysEmpty(t *testing.T) {
	task := &entity.IngestionTask{ID: "t", DocumentID: "d", DatasetID: "kb", UserID: "u1"}
	doc := &entity.Document{Name: ptrStr("r"), Suffix: ".pdf", Type: "pdf", Size: 10, ParserID: "pdf"}
	run := &entity.PipelineOperationLog{RunCount: ptrInt(1), TenantID: "tenant-1"}

	ev := BuildIngestLog(context.Background(), task, doc, run, "task", "RUNNING", "")

	if ev.UserName != "" {
		t.Errorf("UserName = %q, want empty", ev.UserName)
	}
	if ev.TenantName != "" {
		t.Errorf("TenantName = %q, want empty", ev.TenantName)
	}
	if ev.EventTime.IsZero() {
		t.Errorf("EventTime should be set, got zero")
	}
}
