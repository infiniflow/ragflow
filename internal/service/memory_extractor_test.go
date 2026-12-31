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

// memory_extractor_test.go — timezone-semantics tests for the memory
// extractor's timestamp handling (valid_at / invalid_at persistence).

package service

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/server/config"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"

	"gorm.io/gorm"
)

// pinMemoryNow fixes the memory wall clock at the given instant for the
// duration of a test, restoring it afterwards.
func pinMemoryNow(t *testing.T, instant time.Time) {
	t.Helper()
	orig := memoryNow
	memoryNow = func() time.Time { return instant }
	t.Cleanup(func() { memoryNow = orig })
}

// pinMemoryTaskLeaseTimings shortens lease maintenance for focused lifecycle
// tests and restores the production values afterwards.
func pinMemoryTaskLeaseTimings(t *testing.T, interval, timeout time.Duration) {
	t.Helper()
	originalInterval := memoryTaskLeaseRenewInterval
	originalTimeout := memoryTaskLeaseRenewTimeout
	memoryTaskLeaseRenewInterval = interval
	memoryTaskLeaseRenewTimeout = timeout
	t.Cleanup(func() {
		memoryTaskLeaseRenewInterval = originalInterval
		memoryTaskLeaseRenewTimeout = originalTimeout
	})
}

// TestFormatMemoryTimeKeepsParsedWallClock: an offset-bearing or
// Z-suffixed ISO timestamp names an instant: it is converted to the server
// zone the stored layout uses, so the instant is the one the value named
// (a Z value must not be written with its UTC wall clock). Never UTC either.
func TestFormatMemoryTimeKeepsParsedWallClock(t *testing.T) {
	fallback := time.Date(2026, 8, 20, 0, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name  string
		value string
		want  string
	}{
		{name: "offset iso", value: "2026-08-20T10:05:00+08:00", want: "2026-08-20 10:05:00"},
		{name: "offset iso with fractional seconds", value: "2026-08-20T10:05:00.123+08:00", want: "2026-08-20 10:05:00"},
		{name: "zulu iso", value: "2026-08-20T02:05:00Z", want: time.Date(2026, 8, 20, 2, 5, 0, 0, time.UTC).In(time.Local).Format(memoryTimeLayout)},
		{name: "naive iso", value: "2026-08-20T10:05:00", want: "2026-08-20 10:05:00"},
		{name: "storage layout", value: "2026-08-20 10:05:00", want: "2026-08-20 10:05:00"},
		{name: "date only", value: "2026-08-20", want: "2026-08-20 00:00:00"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := formatMemoryTime(test.value, fallback); got != test.want {
				t.Fatalf("formatMemoryTime(%q) = %q, want %q", test.value, got, test.want)
			}
		})
	}
}

// TestFormatMemoryTimeFallbackKeepsFallbackLocation: empty or unparseable
// input falls back to the supplied time formatted in its own location, so
// callers passing time.Now() persist server-local wall clock.
func TestFormatMemoryTimeFallbackKeepsFallbackLocation(t *testing.T) {
	fallback := time.Date(2026, 8, 20, 10, 5, 0, 0, time.FixedZone("UTC+8", 8*3600))
	for _, value := range []string{"", "   ", "not a timestamp", "0000-07-16", "0000-07-16 00:00:00", "0000-07-16T00:00:00Z"} {
		if got := formatMemoryTime(value, fallback); got != "2026-08-20 10:05:00" {
			t.Fatalf("formatMemoryTime(%q) = %q, want fallback wall clock %q", value, got, "2026-08-20 10:05:00")
		}
	}
}

func TestNormalizeMemoryTimeRejectsOutOfRangeYear(t *testing.T) {
	for _, value := range []string{"0000-07-16", "0000-07-16 00:00:00", "0000-07-16T00:00:00", "0000-07-16T00:00:00Z"} {
		if got, ok := normalizeMemoryTime(value); ok || got != "" {
			t.Fatalf("normalizeMemoryTime(%q) = (%q, %t), want (\"\", false)", value, got, ok)
		}
		if got, _, err := NormalizeConversationAt(value); err == nil || got != "" {
			t.Fatalf("NormalizeConversationAt(%q) = (%q, %v), want error", value, got, err)
		}
	}
	for _, tc := range []struct {
		value string
		want  string
	}{
		{value: "0001-01-01", want: "0001-01-01 00:00:00"},
		{value: "9999-12-31", want: "9999-12-31 00:00:00"},
	} {
		if got, ok := normalizeMemoryTime(tc.value); !ok || got != tc.want {
			t.Fatalf("normalizeMemoryTime(%q) = (%q, %t), want (%q, true)", tc.value, got, ok, tc.want)
		}
		if got, original, err := NormalizeConversationAt(tc.value); err != nil || got != tc.want || original != "" {
			t.Fatalf("NormalizeConversationAt(%q) = (%q, %v), want (%q, nil)", tc.value, got, err, tc.want)
		}
	}
}

// TestBuildExtractedMessageValidAtSemantics: extracted messages persist the
// LLM-supplied wall clock as-is and fall back to the (server-local) now.
func TestBuildExtractedMessageValidAtSemantics(t *testing.T) {
	msg := MemoryMessage{UserID: "u1", AgentID: "a1", SessionID: "s1"}
	now := time.Date(2026, 8, 20, 10, 5, 0, 0, time.Local)

	materialized := materializeMemoryExtraction(t.Context(), []extractedMemory{{
		MessageType: "fact",
		Content:     "likes coffee",
		ValidAt:     "2026-08-20T10:05:00+08:00",
	}}, now, nil)
	withLLMTime := buildExtractedMessage(42, "mem-1", msg, materialized[0])
	if got := withLLMTime["valid_at"]; got != "2026-08-20 10:05:00" {
		t.Fatalf("valid_at = %v, want LLM wall clock %q", got, "2026-08-20 10:05:00")
	}

	materialized = materializeMemoryExtraction(t.Context(), []extractedMemory{{
		MessageType: "fact",
		Content:     "likes coffee",
	}}, now, nil)
	fallbackOnly := buildExtractedMessage(42, "mem-1", msg, materialized[0])
	if got := fallbackOnly["valid_at"]; got != now.Format(memoryTimeLayout) {
		t.Fatalf("valid_at = %v, want fallback %q", got, now.Format(memoryTimeLayout))
	}

	materialized = materializeMemoryExtraction(t.Context(), []extractedMemory{{
		MessageType: "fact",
		Content:     "likes coffee",
		InvalidAt:   "   ",
	}}, now, nil)
	blankInvalidAt := buildExtractedMessage(42, "mem-1", msg, materialized[0])
	if got := blankInvalidAt["invalid_at"]; got != nil {
		t.Fatalf("invalid_at = %#v, want nil for whitespace-only input", got)
	}
}

// TestBuildExtractedMessageAnchorsAnOpenFactToItsMention pins the write-side
// time anchor for a statement with no occurrence window (a conversation fact or
// a note): valid_at falls back to mentioned_at, so the time arm and the as-of
// filter can reach the row instead of skipping it for having no timestamp.
func TestBuildExtractedMessageAnchorsAnOpenFactToItsMention(t *testing.T) {
	turnAt := time.Date(2026, 3, 14, 9, 30, 0, 0, time.Local)
	msg := MemoryMessage{
		UserID:    "u1",
		AgentID:   "a1",
		SessionID: "s1",
		CreatedAt: turnAt.Format(memoryTimeLayout),
	}
	row := buildExtractedMessage(42, "mem-1", msg, extractedMemory{
		MessageID:   8,
		MessageType: "memory_facts",
		Content:     "Alice leads infrastructure",
	})

	if got := row["valid_at"]; got != "2026-03-14 09:30:00" {
		t.Fatalf("valid_at = %v, want the mention time", got)
	}
	if got := row["mentioned_at"]; got != "2026-03-14 09:30:00" {
		t.Fatalf("mentioned_at = %v", got)
	}
	if _, ok := row["valid_at_flt"]; !ok {
		t.Fatal("a row without occurred_start must still carry the numeric time companion")
	}

	explicit := buildExtractedMessage(42, "mem-1", msg, extractedMemory{
		MessageID:   9,
		MessageType: "memory_facts",
		Content:     "Alice visited Paris",
		ValidAt:     "2026-02-01 00:00:00",
	})
	if got := explicit["valid_at"]; got != "2026-02-01 00:00:00" {
		t.Fatalf("valid_at = %v, want the occurrence window, not the mention time", got)
	}
}

// TestMaterializeMemoryExtractionInvalidAtStaysValidWhenUnparseable: an
// invalid_at the LLM made up must not become "expired at extraction time".
// Python stores nothing for it (fallback=""), so the Go side must persist nil
// and keep the memory valid; parseable values keep their own wall clock.
func TestMaterializeMemoryExtractionInvalidAtStaysValidWhenUnparseable(t *testing.T) {
	msg := MemoryMessage{UserID: "u1", AgentID: "a1", SessionID: "s1"}
	now := time.Date(2026, 8, 20, 10, 5, 0, 0, time.Local)

	for _, test := range []struct {
		name      string
		invalidAt string
		want      any
	}{
		{name: "unparseable", invalidAt: "last summer", want: nil},
		{name: "year zero", invalidAt: "0000-07-16 00:00:00", want: nil},
		{name: "empty", invalidAt: "", want: nil},
		{name: "parseable", invalidAt: "2026-12-31T23:59:59+08:00", want: "2026-12-31 23:59:59"},
	} {
		t.Run(test.name, func(t *testing.T) {
			materialized := materializeMemoryExtraction(t.Context(), []extractedMemory{{
				MessageType: "fact",
				Content:     "likes coffee",
				InvalidAt:   test.invalidAt,
			}}, now, nil)
			got := buildExtractedMessage(42, "mem-1", msg, materialized[0])["invalid_at"]
			if got != test.want {
				t.Fatalf("invalid_at = %#v, want %#v", got, test.want)
			}
		})
	}
}

func TestMaterializeMemoryExtractionDropsInvalidOccurredWindow(t *testing.T) {
	now := time.Date(2026, 8, 20, 10, 5, 0, 0, time.Local)
	materialized := materializeMemoryExtraction(t.Context(), []extractedMemory{{
		MessageType:   "memory_facts",
		Content:       "User's birthday is July 16 | When: July 16",
		ValidAt:       "0000-07-16",
		OccurredStart: "0000-07-16",
		OccurredEnd:   "0000-07-16",
		InvalidAt:     "0000-07-16",
	}}, now, nil)

	got := materialized[0]
	if got.ValidAt != "2026-08-20 10:05:00" {
		t.Fatalf("ValidAt = %q, want reference fallback", got.ValidAt)
	}
	if got.OccurredStart != "" || got.OccurredEnd != "" {
		t.Fatalf("occurred window = %q..%q, want empty", got.OccurredStart, got.OccurredEnd)
	}
	if got.InvalidAt != "" {
		t.Fatalf("InvalidAt = %q, want empty", got.InvalidAt)
	}
}

func TestMaterializeMemoryExtractionPreservesFutureOccurrences(t *testing.T) {
	now := time.Date(2026, 3, 1, 10, 0, 0, 0, time.Local)
	result := materializeMemoryExtraction(t.Context(), []extractedMemory{{
		ValidAt: "2026-04-10", OccurredStart: "2026-04-10", OccurredEnd: "2026-04-15", InvalidAt: "2026-05-01",
	}}, now, nil)
	got := result[0]
	if got.ValidAt != now.Format(memoryTimeLayout) || got.OccurredStart != "2026-04-10 00:00:00" ||
		got.OccurredEnd != "2026-04-15 00:00:00" || got.InvalidAt != "2026-05-01 00:00:00" {
		t.Fatalf("future plan times = %+v", got)
	}
}

// TestBuildExtractedMessageUsesStandardDocumentID ensures extracted items
// use the standard memoryID_messageID identity expected by GetMessageContent.
func TestBuildExtractedMessageUsesStandardDocumentID(t *testing.T) {
	msg := MemoryMessage{UserID: "u1", AgentID: "a1", SessionID: "s1"}
	now := time.Date(2026, 8, 20, 10, 5, 0, 0, time.Local)
	item := extractedMemory{
		MessageID:   8,
		MessageType: "fact",
		Content:     "likes coffee",
		ValidAt:     now.Format(memoryTimeLayout),
	}

	extracted := buildExtractedMessage(42, "mem-1", msg, item)
	gotID, ok := extracted["id"].(string)
	if !ok || gotID != "mem-1_8" {
		t.Fatalf("extracted message id = %#v, want %q", extracted["id"], "mem-1_8")
	}
}

// TestMemoryExtractionCheckpointRoundTripPreservesMaterializedFields verifies
// retries reuse the same message id and timestamps.
func TestMemoryExtractionCheckpointRoundTripPreservesMaterializedFields(t *testing.T) {
	want := []extractedMemory{{
		MessageID:   1700000000000000123,
		MessageType: "fact",
		Content:     "likes coffee",
		ValidAt:     "2026-08-20 10:05:00",
	}}
	encoded, err := encodeMemoryExtraction(want)
	if err != nil {
		t.Fatalf("encodeMemoryExtraction: %v", err)
	}
	got, err := decodeMemoryExtraction(encoded)
	if err != nil {
		t.Fatalf("decodeMemoryExtraction: %v", err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], want[0]) {
		t.Fatalf("checkpoint round trip = %+v, want %+v", got, want)
	}
}

// TestExtractMemoryTaskMarksMissingMemoryPermanent verifies a deleted memory
// terminates its durable task instead of entering the retry schedule forever.
func TestExtractMemoryTaskMarksMissingMemoryPermanent(t *testing.T) {
	db := testutil.SetupTestDB(t, &entity.Memory{}, &entity.User{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	_, err := svc.extractMemoryTask(t.Context(), &entity.MemoryTask{MemoryID: "missing-memory"}, MemoryMessage{})
	if !errors.Is(err, errPermanentMemoryTask) || !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("extractMemoryTask error = %v, want permanent missing-memory error", err)
	}
}

// TestExtractMemoryTaskKeepsLookupFailureRetryable verifies an unexpected
// database failure is not mistaken for a deleted dependency.
func TestExtractMemoryTaskKeepsLookupFailureRetryable(t *testing.T) {
	db := testutil.SetupTestDB(t, &entity.Task{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	_, err := svc.extractMemoryTask(t.Context(), &entity.MemoryTask{MemoryID: "memory-1"}, MemoryMessage{})
	if err == nil || errors.Is(err, errPermanentMemoryTask) {
		t.Fatalf("extractMemoryTask error = %v, want retryable database error", err)
	}
}

// TestExtractByLLMMarksMissingModelPermanent verifies a deleted model
// reference terminates its durable task before any model call is attempted.
func TestExtractByLLMMarksMissingModelPermanent(t *testing.T) {
	db := testutil.SetupTestDB(t, &entity.TenantModel{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	mem := &CreateMemoryResponse{Memory: entity.Memory{
		TenantID: "tenant-1",
		LLMID:    "deleted-model-id",
	}}
	_, err := svc.extractByLLM(t.Context(), mem, resolveMemoryCompileKinds([]string{"memory_facts"}), MemoryMessage{}, &entity.MemoryTask{TaskID: "task-X"})
	if !errors.Is(err, errPermanentMemoryTask) || !errors.Is(err, errModelConfigUnavailable) {
		t.Fatalf("extractByLLM error = %v, want permanent missing-model error", err)
	}
}

// TestExtractByLLMMarksInvalidModelConfigPermanent verifies malformed
// provider-instance configuration terminates the durable task.
func TestExtractByLLMMarksInvalidModelConfigPermanent(t *testing.T) {
	db := testutil.SetupTestDB(t,
		&entity.TenantModel{},
		&entity.TenantModelProvider{},
		&entity.TenantModelInstance{},
	)
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	if err := db.Create(&entity.TenantModelProvider{
		ID:           "provider-1",
		ProviderName: "OpenAI",
		TenantID:     "tenant-1",
	}).Error; err != nil {
		t.Fatalf("create model provider: %v", err)
	}
	if err := db.Create(&entity.TenantModelInstance{
		ID:           "instance-1",
		InstanceName: "default",
		ProviderID:   "provider-1",
		APIKey:       "test-key",
		Status:       "active",
		Extra:        "{",
	}).Error; err != nil {
		t.Fatalf("create model instance: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	mem := &CreateMemoryResponse{Memory: entity.Memory{
		TenantID: "tenant-1",
		LLMID:    "gpt-4o@default@OpenAI",
	}}
	_, err := svc.extractByLLM(t.Context(), mem, resolveMemoryCompileKinds([]string{"memory_facts"}), MemoryMessage{}, &entity.MemoryTask{TaskID: "task-X"})
	if !errors.Is(err, errPermanentMemoryTask) || !errors.Is(err, errModelConfigUnavailable) {
		t.Fatalf("extractByLLM error = %v, want permanent invalid-model-config error", err)
	}
}

// TestHandleSaveToMemoryTaskResumesStoredCheckpoint verifies durable state,
// rather than stale UI progress, determines where execution resumes.
func TestHandleSaveToMemoryTaskResumesStoredCheckpoint(t *testing.T) {
	pinMemoryNow(t, time.Date(2026, 8, 20, 10, 5, 0, 0, time.UTC))
	db := testutil.SetupTestDB(t, &entity.Task{}, &entity.MemoryTask{}, &entity.Memory{}, &entity.MemoryConsolidation{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	progressMsg := "stale UI state"
	if err := db.Create(&entity.Task{
		ID:          "task-1",
		DocID:       "memory-1",
		TaskType:    "memory",
		Progress:    -1,
		ProgressMsg: &progressMsg,
	}).Error; err != nil {
		t.Fatalf("create generic task: %v", err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID:   "task-1",
		MemoryID: "memory-1",
		Kind:     entity.MemoryTaskKindExtract,
		SourceID: 42,
		Input:    entity.JSONMap{},
		State:    entity.MemoryTaskStateStored,
	}).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	disposition, err := svc.HandleSaveToMemoryTask(t.Context(), "task-1", "worker-1")
	if err != nil || disposition != MemoryTaskAcknowledge {
		t.Fatalf("HandleSaveToMemoryTask disposition=%v err=%v", disposition, err)
	}
	stored, err := svc.memoryTaskDAO.GetByID(t.Context(), db, "task-1")
	if err != nil {
		t.Fatalf("load memory task: %v", err)
	}
	if stored.State != entity.MemoryTaskStateCompleted {
		t.Fatalf("memory task state = %q, want completed", stored.State)
	}
	var task entity.Task
	if err = db.First(&task, "id = ?", "task-1").Error; err != nil {
		t.Fatalf("load generic task: %v", err)
	}
	if task.Progress != 1 {
		t.Fatalf("generic task progress = %v, want 1", task.Progress)
	}
}

// TestHandleSaveToMemoryTaskRetriesCompletionFromStored verifies a failed UI
// progress write leaves the durable checkpoint at stored and the next attempt
// performs only the final transaction.
func TestHandleSaveToMemoryTaskRetriesCompletionFromStored(t *testing.T) {
	now := time.Date(2026, 8, 20, 10, 5, 0, 0, time.UTC)
	originalNow := memoryNow
	memoryNow = func() time.Time { return now }
	t.Cleanup(func() { memoryNow = originalNow })

	db := testutil.SetupTestDB(t, &entity.Task{}, &entity.MemoryTask{}, &entity.Memory{}, &entity.MemoryConsolidation{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	progressMsg := "stored"
	if err := db.Create(&entity.Task{
		ID:          "task-completion-retry",
		DocID:       "memory-1",
		TaskType:    "memory",
		Progress:    0.5,
		ProgressMsg: &progressMsg,
	}).Error; err != nil {
		t.Fatalf("create generic task: %v", err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID:   "task-completion-retry",
		MemoryID: "memory-1",
		Kind:     entity.MemoryTaskKindExtract,
		SourceID: 42,
		Input:    entity.JSONMap{},
		State:    entity.MemoryTaskStateStored,
	}).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}
	if err := db.Exec(`
		CREATE TRIGGER fail_memory_task_completion_progress
		BEFORE UPDATE ON task
		BEGIN
			SELECT RAISE(FAIL, 'forced completion progress failure');
		END
	`).Error; err != nil {
		t.Fatalf("create update trigger: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	disposition, err := svc.HandleSaveToMemoryTask(t.Context(), "task-completion-retry", "worker-1")
	if err == nil || disposition != MemoryTaskAcknowledge {
		t.Fatalf("first attempt disposition=%v err=%v, want acknowledged scheduled retry", disposition, err)
	}
	stored, err := svc.memoryTaskDAO.GetByID(t.Context(), db, "task-completion-retry")
	if err != nil {
		t.Fatalf("load stored checkpoint: %v", err)
	}
	if stored.State != entity.MemoryTaskStateStored || stored.NextRetryAt == nil {
		t.Fatalf("first attempt state/retry = %q/%v, want stored with retry", stored.State, stored.NextRetryAt)
	}
	if err = db.Exec("DROP TRIGGER fail_memory_task_completion_progress").Error; err != nil {
		t.Fatalf("drop update trigger: %v", err)
	}
	now = *stored.NextRetryAt

	disposition, err = svc.HandleSaveToMemoryTask(t.Context(), "task-completion-retry", "worker-2")
	if err != nil || disposition != MemoryTaskAcknowledge {
		t.Fatalf("retry disposition=%v err=%v, want completed acknowledgement", disposition, err)
	}
	completed, err := svc.memoryTaskDAO.GetByID(t.Context(), db, "task-completion-retry")
	if err != nil {
		t.Fatalf("load completed task: %v", err)
	}
	if completed.State != entity.MemoryTaskStateCompleted {
		t.Fatalf("retry state = %q, want completed", completed.State)
	}
}

// TestHandleSaveToMemoryTaskResumesExtractedWithoutLLM verifies an extracted
// checkpoint skips extraction even when no memory/LLM dependency is available.
func TestHandleSaveToMemoryTaskResumesExtractedWithoutLLM(t *testing.T) {
	pinMemoryNow(t, time.Date(2026, 8, 20, 10, 5, 0, 0, time.UTC))
	db := testutil.SetupTestDB(t, &entity.Task{}, &entity.MemoryTask{}, &entity.Memory{}, &entity.MemoryConsolidation{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	progressMsg := "extracted"
	if err := db.Create(&entity.Task{
		ID:          "task-extracted-resume",
		DocID:       "memory-1",
		TaskType:    "memory",
		Progress:    0.5,
		ProgressMsg: &progressMsg,
	}).Error; err != nil {
		t.Fatalf("create generic task: %v", err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID:     "task-extracted-resume",
		MemoryID:   "memory-1",
		Kind:       entity.MemoryTaskKindExtract,
		SourceID:   42,
		Input:      entity.JSONMap{"agent_id": "agent-1"},
		State:      entity.MemoryTaskStateExtracted,
		Extraction: entity.JSONSlice{},
	}).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	disposition, err := svc.HandleSaveToMemoryTask(t.Context(), "task-extracted-resume", "worker-1")
	if err != nil || disposition != MemoryTaskAcknowledge {
		t.Fatalf("HandleSaveToMemoryTask disposition=%v err=%v", disposition, err)
	}
	stored, err := svc.memoryTaskDAO.GetByID(t.Context(), db, "task-extracted-resume")
	if err != nil {
		t.Fatalf("load memory task: %v", err)
	}
	if stored.State != entity.MemoryTaskStateCompleted {
		t.Fatalf("memory task state = %q, want completed", stored.State)
	}
}

// TestHandleSaveToMemoryTaskLeavesActiveLeaseUnsettled verifies an early
// redelivery is preserved while another worker still owns the durable lease.
func TestHandleSaveToMemoryTaskLeavesActiveLeaseUnsettled(t *testing.T) {
	now := time.Date(2026, 8, 20, 10, 5, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := testutil.SetupTestDB(t, &entity.MemoryTask{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	if err := db.Create(&entity.MemoryTask{
		TaskID:   "task-live-lease",
		MemoryID: "memory-1",
		Kind:     entity.MemoryTaskKindExtract,
		SourceID: 42,
		Input:    entity.JSONMap{},
		State:    entity.MemoryTaskStatePending,
	}).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}
	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	if _, acquired, err := svc.memoryTaskDAO.Claim(t.Context(), db, "task-live-lease", "worker-1", now, memoryTaskLeaseTTL, memoryTaskMaxAttempts); err != nil || !acquired {
		t.Fatalf("Claim acquired=%v err=%v, want acquired", acquired, err)
	}

	disposition, err := svc.HandleSaveToMemoryTask(t.Context(), "task-live-lease", "worker-2")
	if err != nil || disposition != MemoryTaskLeaveUnsettled {
		t.Fatalf("HandleSaveToMemoryTask disposition=%v err=%v, want unsettled live-lease delivery", disposition, err)
	}
}

// TestHandleSaveToMemoryTaskFailsTaskMissingDurableState verifies a known
// unfinished memory task is made visibly terminal instead of silently lost.
func TestHandleSaveToMemoryTaskFailsTaskMissingDurableState(t *testing.T) {
	db := testutil.SetupTestDB(t, &entity.Task{}, &entity.MemoryTask{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	progressMsg := "queued"
	if err := db.Create(&entity.Task{
		ID:          "task-missing-state",
		DocID:       "memory-1",
		TaskType:    common.TaskTypeMemory,
		Progress:    0,
		ProgressMsg: &progressMsg,
	}).Error; err != nil {
		t.Fatalf("create generic task: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	disposition, err := svc.HandleSaveToMemoryTask(t.Context(), "task-missing-state", "worker-1")
	if err == nil || disposition != MemoryTaskAcknowledge || !strings.Contains(err.Error(), "missing durable execution state") {
		t.Fatalf("HandleSaveToMemoryTask disposition=%v err=%v, want acknowledged explicit failure", disposition, err)
	}
	var task entity.Task
	if err = db.First(&task, "id = ?", "task-missing-state").Error; err != nil {
		t.Fatalf("load generic task: %v", err)
	}
	if task.Progress != -1 || task.ProgressMsg == nil || !strings.Contains(*task.ProgressMsg, "save the message again") {
		t.Fatalf("generic task progress/message = %v/%v, want visible upgrade failure", task.Progress, task.ProgressMsg)
	}
}

// TestHandleSaveToMemoryTaskAcknowledgesUnknownID verifies a delivery without
// either durable or generic task state remains distinguishable from known work
// that must be projected as failed.
func TestHandleSaveToMemoryTaskAcknowledgesUnknownID(t *testing.T) {
	db := testutil.SetupTestDB(t, &entity.Task{}, &entity.MemoryTask{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	disposition, err := svc.HandleSaveToMemoryTask(t.Context(), "unknown-task", "worker-1")
	if err == nil || disposition != MemoryTaskAcknowledge || !strings.Contains(err.Error(), "is not found") {
		t.Fatalf("HandleSaveToMemoryTask disposition=%v err=%v, want acknowledged unknown task", disposition, err)
	}
}

// TestHandleSaveToMemoryTaskDoesNotReportUnpersistedExtraction verifies a
// failed extraction checkpoint leaves the best-effort UI projection behind it.
func TestHandleSaveToMemoryTaskDoesNotReportUnpersistedExtraction(t *testing.T) {
	now := time.Date(2026, 8, 20, 10, 5, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := testutil.SetupTestDB(t, &entity.User{}, &entity.Memory{}, &entity.Task{}, &entity.MemoryTask{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	if err := db.Create(&entity.Memory{
		ID:               "memory-raw",
		Name:             "raw memory",
		TenantID:         "tenant-1",
		MemoryType:       dao.MemoryTypeRaw,
		StorageType:      "table",
		Permissions:      "me",
		ForgettingPolicy: "FIFO",
	}).Error; err != nil {
		t.Fatalf("create memory: %v", err)
	}
	progressMsg := "queued"
	if err := db.Create(&entity.Task{
		ID:          "task-checkpoint-failure",
		DocID:       "memory-raw",
		TaskType:    common.TaskTypeMemory,
		ProgressMsg: &progressMsg,
	}).Error; err != nil {
		t.Fatalf("create generic task: %v", err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID:   "task-checkpoint-failure",
		MemoryID: "memory-raw",
		Kind:     entity.MemoryTaskKindExtract,
		SourceID: 42,
		Input:    entity.JSONMap{"agent_id": "agent-1"},
		State:    entity.MemoryTaskStatePending,
	}).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}
	if err := db.Exec(`
		CREATE TRIGGER fail_memory_extraction_checkpoint
		BEFORE UPDATE ON memory_task
		WHEN NEW.state = 'extracted'
		BEGIN
			SELECT RAISE(FAIL, 'forced extraction checkpoint failure');
		END
	`).Error; err != nil {
		t.Fatalf("create checkpoint trigger: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	disposition, err := svc.HandleSaveToMemoryTask(t.Context(), "task-checkpoint-failure", "worker-1")
	if err == nil || disposition != MemoryTaskAcknowledge {
		t.Fatalf("HandleSaveToMemoryTask disposition=%v err=%v, want acknowledged scheduled retry", disposition, err)
	}
	var task entity.Task
	if err = db.First(&task, "id = ?", "task-checkpoint-failure").Error; err != nil {
		t.Fatalf("load generic task: %v", err)
	}
	if task.Progress != 0 || task.ProgressMsg == nil || *task.ProgressMsg != "queued" {
		t.Fatalf("generic task progress/message = %v/%v, want unchanged before checkpoint", task.Progress, task.ProgressMsg)
	}
}

// TestPersistMemoryTaskFailureSchedulesRetry verifies a transient execution
// failure is durably scheduled before the current delivery is acknowledged.
func TestPersistMemoryTaskFailureSchedulesRetry(t *testing.T) {
	now := time.Date(2026, 8, 20, 10, 5, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := testutil.SetupTestDB(t, &entity.Task{}, &entity.MemoryTask{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	if err := db.Create(&entity.MemoryTask{
		TaskID:   "task-retry",
		MemoryID: "memory-1",
		Kind:     entity.MemoryTaskKindExtract,
		SourceID: 42,
		Input:    entity.JSONMap{},
		State:    entity.MemoryTaskStatePending,
	}).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	claimed, acquired, err := svc.memoryTaskDAO.Claim(t.Context(), db, "task-retry", "worker-1", now, memoryTaskLeaseTTL, memoryTaskMaxAttempts)
	if err != nil || !acquired {
		t.Fatalf("Claim acquired=%v err=%v, want acquired", acquired, err)
	}
	disposition, err := svc.persistMemoryTaskFailure(t.Context(), claimed.MemoryTask, "worker-1", errors.New("temporary failure"))
	if err == nil || disposition != MemoryTaskAcknowledge {
		t.Fatalf("persistMemoryTaskFailure disposition=%v err=%v, want acknowledged failure", disposition, err)
	}
	stored, err := svc.memoryTaskDAO.GetByID(t.Context(), db, "task-retry")
	if err != nil {
		t.Fatalf("load memory task: %v", err)
	}
	if stored.State != entity.MemoryTaskStatePending {
		t.Fatalf("memory task state = %q, want pending", stored.State)
	}
	wantRetryAt := now.Add(memoryTaskRetryInitialDelay)
	if stored.NextRetryAt == nil || !stored.NextRetryAt.Equal(wantRetryAt) {
		t.Fatalf("next retry at = %v, want %v", stored.NextRetryAt, wantRetryAt)
	}
	if stored.LeaseOwner != "" || stored.LeaseExpiresAt != nil {
		t.Fatalf("lease = %q/%v, want released", stored.LeaseOwner, stored.LeaseExpiresAt)
	}
	if stored.AttemptCount != 1 || stored.LastError == "" {
		t.Fatalf("attempt/error = %d/%q, want one failed attempt", stored.AttemptCount, stored.LastError)
	}
}

// TestPersistMemoryTaskFailureStopsAtMaxAttempts verifies a retryable error
// becomes terminal once the claimed-attempt limit is reached.
func TestPersistMemoryTaskFailureStopsAtMaxAttempts(t *testing.T) {
	now := time.Date(2026, 8, 20, 10, 5, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := testutil.SetupTestDB(t, &entity.Task{}, &entity.MemoryTask{}, &entity.Memory{}, &entity.MemoryConsolidation{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	progressMsg := "queued"
	if err := db.Create(&entity.Task{
		ID:          "task-max-attempts",
		DocID:       "memory-1",
		TaskType:    common.TaskTypeMemory,
		ProgressMsg: &progressMsg,
	}).Error; err != nil {
		t.Fatalf("create generic task: %v", err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID:       "task-max-attempts",
		MemoryID:     "memory-1",
		Kind:         entity.MemoryTaskKindExtract,
		SourceID:     42,
		Input:        entity.JSONMap{},
		State:        entity.MemoryTaskStatePending,
		AttemptCount: memoryTaskMaxAttempts - 1,
	}).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	claimed, acquired, err := svc.memoryTaskDAO.Claim(t.Context(), db, "task-max-attempts", "worker-1", now, memoryTaskLeaseTTL, memoryTaskMaxAttempts)
	if err != nil || !acquired {
		t.Fatalf("Claim acquired=%v err=%v, want acquired", acquired, err)
	}
	disposition, err := svc.persistMemoryTaskFailure(t.Context(), claimed.MemoryTask, "worker-1", errors.New("empty response from chat model"))
	if err == nil || disposition != MemoryTaskAcknowledge || !strings.Contains(err.Error(), "failed after 10 attempts") {
		t.Fatalf("persistMemoryTaskFailure disposition=%v err=%v, want acknowledged terminal failure", disposition, err)
	}

	stored, err := svc.memoryTaskDAO.GetByID(t.Context(), db, claimed.TaskID)
	if err != nil {
		t.Fatalf("load memory task: %v", err)
	}
	if stored.State != entity.MemoryTaskStateFailed || stored.AttemptCount != memoryTaskMaxAttempts || stored.NextRetryAt != nil {
		t.Fatalf("memory task state/attempt/retry = %q/%d/%v, want failed/%d/nil", stored.State, stored.AttemptCount, stored.NextRetryAt, memoryTaskMaxAttempts)
	}
	var task entity.Task
	if err = db.First(&task, "id = ?", claimed.TaskID).Error; err != nil {
		t.Fatalf("load generic task: %v", err)
	}
	if task.Progress != -1 || task.ProgressMsg == nil || !strings.Contains(*task.ProgressMsg, "failed after 10 attempts") {
		t.Fatalf("generic task progress/message = %v/%v, want terminal retry-limit error", task.Progress, task.ProgressMsg)
	}
}

// TestPersistMemoryTaskFailureLeavesDeliveryUnsettledWhenRetryWriteFails
// verifies the broker message is preserved when no durable retry decision can
// be recorded.
func TestPersistMemoryTaskFailureLeavesDeliveryUnsettledWhenRetryWriteFails(t *testing.T) {
	now := time.Date(2026, 8, 20, 10, 5, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	db := testutil.SetupTestDB(t, &entity.MemoryTask{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	if err := db.Create(&entity.MemoryTask{
		TaskID:   "task-retry-write-failure",
		MemoryID: "memory-1",
		Kind:     entity.MemoryTaskKindExtract,
		SourceID: 42,
		Input:    entity.JSONMap{},
		State:    entity.MemoryTaskStatePending,
	}).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	claimed, acquired, err := svc.memoryTaskDAO.Claim(t.Context(), db, "task-retry-write-failure", "worker-1", now, memoryTaskLeaseTTL, memoryTaskMaxAttempts)
	if err != nil || !acquired {
		t.Fatalf("Claim acquired=%v err=%v, want acquired", acquired, err)
	}
	if err = db.Exec(`
		CREATE TRIGGER fail_memory_task_retry_update
		BEFORE UPDATE ON memory_task
		BEGIN
			SELECT RAISE(FAIL, 'forced retry update failure');
		END
	`).Error; err != nil {
		t.Fatalf("create retry trigger: %v", err)
	}

	disposition, err := svc.persistMemoryTaskFailure(t.Context(), claimed.MemoryTask, "worker-1", errors.New("temporary failure"))
	if err == nil || disposition != MemoryTaskLeaveUnsettled {
		t.Fatalf("persistMemoryTaskFailure disposition=%v err=%v, want unsettled failure", disposition, err)
	}
}

// TestRunClaimedMemoryTaskPersistsPanic verifies a state-machine panic is
// converted into the normal durable retry path after lease renewal stops.
func TestRunClaimedMemoryTaskPersistsPanic(t *testing.T) {
	now := time.Date(2026, 8, 20, 10, 5, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	pinMemoryTaskLeaseTimings(t, 10*time.Millisecond, 10*time.Millisecond)
	db := testutil.SetupTestDB(t, &entity.MemoryTask{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	expiresAt := now.Add(time.Minute)
	task := &entity.MemoryTask{
		TaskID:         "task-panic-cleanup",
		MemoryID:       "memory-1",
		Kind:           entity.MemoryTaskKindExtract,
		SourceID:       42,
		Input:          entity.JSONMap{},
		State:          entity.MemoryTaskStatePending,
		LeaseOwner:     "worker-1",
		LeaseExpiresAt: &expiresAt,
	}
	if err := db.Create(task).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	svc.resumeTask = func(context.Context, *entity.MemoryTask, string) error {
		panic("simulated state-machine panic")
	}
	disposition, runErr := svc.runClaimedMemoryTask(t.Context(), task, "worker-1")
	if runErr == nil || disposition != MemoryTaskAcknowledge || !strings.Contains(runErr.Error(), "panicked: simulated state-machine panic") {
		t.Fatalf("runClaimedMemoryTask disposition=%v err=%v, want acknowledged persisted panic", disposition, runErr)
	}

	time.Sleep(3 * memoryTaskLeaseRenewInterval)
	stored, err := svc.memoryTaskDAO.GetByID(t.Context(), db, task.TaskID)
	if err != nil {
		t.Fatalf("load memory task: %v", err)
	}
	if stored.State != entity.MemoryTaskStatePending || stored.NextRetryAt == nil || stored.LeaseOwner != "" || stored.LeaseExpiresAt != nil {
		t.Fatalf("memory task after panic = %+v, want pending scheduled retry with released lease", stored)
	}
	if !strings.Contains(stored.LastError, "panicked: simulated state-machine panic") {
		t.Fatalf("last error = %q, want persisted panic", stored.LastError)
	}
}

// TestRenewMemoryTaskLeaseRetriesTransientError verifies one failed renewal
// does not discard in-flight work while the last confirmed lease is healthy.
func TestRenewMemoryTaskLeaseRetriesTransientError(t *testing.T) {
	now := time.Date(2026, 8, 20, 10, 5, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	pinMemoryTaskLeaseTimings(t, 5*time.Millisecond, 10*time.Millisecond)
	db := testutil.SetupTestDB(t, &entity.MemoryTask{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	expiresAt := now.Add(time.Minute)
	if err := db.Create(&entity.MemoryTask{
		TaskID:         "task-renew-transient",
		MemoryID:       "memory-1",
		Kind:           entity.MemoryTaskKindExtract,
		SourceID:       42,
		Input:          entity.JSONMap{},
		State:          entity.MemoryTaskStatePending,
		LeaseOwner:     "worker-1",
		LeaseExpiresAt: &expiresAt,
	}).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}
	var attempts atomic.Int32
	if err := db.Callback().Update().Before("gorm:update").Register("fail_first_memory_task_lease_renewal", func(tx *gorm.DB) {
		if attempts.Add(1) == 1 {
			tx.AddError(errors.New("transient renewal failure"))
		}
	}); err != nil {
		t.Fatalf("register renewal callback: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	runCtx, cancel := context.WithCancel(t.Context())
	renewErr := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.renewMemoryTaskLease(runCtx, cancel, "task-renew-transient", "worker-1", expiresAt, renewErr)
	}()

	wantExpiresAt := now.Add(memoryTaskLeaseTTL)
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-deadline.C:
			cancel()
			<-done
			t.Fatal("lease was not renewed after a transient failure")
		case <-poll.C:
			stored, err := svc.memoryTaskDAO.GetByID(t.Context(), db, "task-renew-transient")
			if err != nil {
				t.Fatalf("load memory task: %v", err)
			}
			if stored.LeaseExpiresAt == nil || !stored.LeaseExpiresAt.Equal(wantExpiresAt) {
				continue
			}
			if attempts.Load() < 2 {
				t.Fatalf("renewal attempts = %d, want at least 2", attempts.Load())
			}
			if runCtx.Err() != nil {
				t.Fatalf("run context canceled after recoverable renewal error: %v", runCtx.Err())
			}
			select {
			case err := <-renewErr:
				t.Fatalf("renewal reported terminal error after recovery: %v", err)
			default:
			}
			cancel()
			<-done
			return
		}
	}
}

// TestRenewMemoryTaskLeaseTimesOutNearExpiry verifies an unresponsive renewal
// cancels execution when no full renewal interval remains on the lease.
func TestRenewMemoryTaskLeaseTimesOutNearExpiry(t *testing.T) {
	now := time.Date(2026, 8, 20, 10, 5, 0, 0, time.UTC)
	pinMemoryNow(t, now)
	pinMemoryTaskLeaseTimings(t, 5*time.Millisecond, 10*time.Millisecond)
	db := testutil.SetupTestDB(t, &entity.MemoryTask{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	expiresAt := now.Add(memoryTaskLeaseRenewInterval)
	if err := db.Create(&entity.MemoryTask{
		TaskID:         "task-renew-timeout",
		MemoryID:       "memory-1",
		Kind:           entity.MemoryTaskKindExtract,
		SourceID:       42,
		Input:          entity.JSONMap{},
		State:          entity.MemoryTaskStatePending,
		LeaseOwner:     "worker-1",
		LeaseExpiresAt: &expiresAt,
	}).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}
	if err := db.Callback().Update().Before("gorm:update").Register("block_memory_task_lease_renewal", func(tx *gorm.DB) {
		<-tx.Statement.Context.Done()
		tx.AddError(tx.Statement.Context.Err())
	}); err != nil {
		t.Fatalf("register blocking update callback: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	runCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	renewErr := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		svc.renewMemoryTaskLease(runCtx, cancel, "task-renew-timeout", "worker-1", expiresAt, renewErr)
	}()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("renewMemoryTaskLease did not stop after update timeout")
	}
	if runCtx.Err() == nil {
		t.Fatal("run context was not canceled after lease renewal timeout")
	}
	select {
	case err := <-renewErr:
		if err == nil || !strings.Contains(err.Error(), context.DeadlineExceeded.Error()) {
			t.Fatalf("renew error = %v, want deadline exceeded", err)
		}
	default:
		t.Fatal("renewMemoryTaskLease did not report the timeout")
	}
}

// TestHandleSaveToMemoryTaskMarksInvalidInputFailed verifies corrupt durable
// input reaches the terminal state and updates the UI progress projection.
func TestHandleSaveToMemoryTaskMarksInvalidInputFailed(t *testing.T) {
	pinMemoryNow(t, time.Date(2026, 8, 20, 10, 5, 0, 0, time.UTC))
	db := testutil.SetupTestDB(t, &entity.Task{}, &entity.MemoryTask{}, &entity.Memory{}, &entity.MemoryConsolidation{})
	cleanup := testutil.ReplaceDBForTest(t, db)
	defer cleanup()

	progressMsg := "queued"
	if err := db.Create(&entity.Task{
		ID:          "task-invalid",
		DocID:       "memory-1",
		TaskType:    "memory",
		Progress:    0,
		ProgressMsg: &progressMsg,
	}).Error; err != nil {
		t.Fatalf("create generic task: %v", err)
	}
	if err := db.Create(&entity.MemoryTask{
		TaskID:   "task-invalid",
		MemoryID: "memory-1",
		Kind:     entity.MemoryTaskKindExtract,
		SourceID: 0,
		Input:    entity.JSONMap{},
		State:    entity.MemoryTaskStatePending,
	}).Error; err != nil {
		t.Fatalf("create memory task: %v", err)
	}

	svc := NewMemoryMessageService(NewMemoryService(dao.DB, engine.Get()))
	disposition, err := svc.HandleSaveToMemoryTask(t.Context(), "task-invalid", "worker-1")
	if err == nil || disposition != MemoryTaskAcknowledge {
		t.Fatalf("HandleSaveToMemoryTask disposition=%v err=%v, want acknowledged terminal failure", disposition, err)
	}
	stored, err := svc.memoryTaskDAO.GetByID(t.Context(), db, "task-invalid")
	if err != nil {
		t.Fatalf("load memory task: %v", err)
	}
	if stored.State != entity.MemoryTaskStateFailed || stored.NextRetryAt != nil {
		t.Fatalf("memory task state/retry = %q/%v, want failed without retry", stored.State, stored.NextRetryAt)
	}
	var task entity.Task
	if err = db.First(&task, "id = ?", "task-invalid").Error; err != nil {
		t.Fatalf("load generic task: %v", err)
	}
	if task.Progress != -1 || task.ProgressMsg == nil || !strings.Contains(*task.ProgressMsg, "invalid source id") {
		t.Fatalf("generic task progress/message = %v/%v, want terminal input error", task.Progress, task.ProgressMsg)
	}
}

// TestMemoryTaskRetryDelay verifies retries use bounded exponential backoff.
func TestMemoryTaskRetryDelay(t *testing.T) {
	for _, test := range []struct {
		attemptCount int
		want         time.Duration
	}{
		{attemptCount: 0, want: 5 * time.Second},
		{attemptCount: 1, want: 5 * time.Second},
		{attemptCount: 2, want: 10 * time.Second},
		{attemptCount: 7, want: 5 * time.Minute},
		{attemptCount: 100, want: 5 * time.Minute},
	} {
		if got := memoryTaskRetryDelay(test.attemptCount); got != test.want {
			t.Errorf("memoryTaskRetryDelay(%d) = %v, want %v", test.attemptCount, got, test.want)
		}
	}
}

// TestUpdateTaskProgressReturnsPersistenceError verifies UI projection writes
// surface persistence failures without becoming execution checkpoints.
func TestUpdateTaskProgressReturnsPersistenceError(t *testing.T) {
	db := testutil.SetupTestDB(t, &entity.MemoryTask{})
	svc := NewMemoryMessageService(NewMemoryService(db, nil))
	until := memoryNow().Add(time.Minute)
	task := &entity.MemoryTask{TaskID: "mem-task-1", MemoryID: "mem-1", Kind: entity.MemoryTaskKindExtract, LeaseOwner: "test", LeaseExpiresAt: &until, Input: entity.JSONMap{}}
	if err := db.Create(task).Error; err != nil {
		t.Fatal(err)
	}
	// The lease is valid, but there is no task projection table.
	if err := svc.updateTaskProgress(t.Context(), task, 0.5, "checkpoint"); err == nil || !strings.Contains(err.Error(), "no such table: task") {
		t.Fatalf("updateTaskProgress error %v, want persistence error", err)
	}
}

// TestNormalizeTimeKeepsOffsetBearingInstants pins the timezone fix: a value
// that carries an offset names an instant, and formatting it as-is kept the
// offset's wall clock while dropping the offset, shifting the stored time.
func TestNormalizeTimeKeepsOffsetBearingInstants(t *testing.T) {
	const original = "2024-05-10T02:00:00Z"
	want := time.Date(2024, 5, 10, 2, 0, 0, 0, time.UTC).In(time.Local).Format(memoryTimeLayout)
	if got, captured, err := NormalizeConversationAt(original); err != nil || got != want || captured != original {
		t.Fatalf("NormalizeConversationAt(Z) = (%q, %q, %v), want %q and %q", got, captured, err, want, original)
	}
	if got, ok := normalizeMemoryTime("2024-05-10T02:00:00Z"); !ok || got != want {
		t.Fatalf("normalizeMemoryTime(Z) = (%q, %v), want %q", got, ok, want)
	}
}

func setupMemoryGraphExtractionFixture(t *testing.T, tenant string) (*entity.Memory, *entity.MemoryTask, MemoryMessage) {
	t.Helper()
	setupMemoryMessageTestDB(t)
	t.Setenv("ALLOW_ANY_HOST", "1")
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var data []map[string]any
		for i := range request.Input {
			data = append(data, map[string]any{
				"object": "embedding", "index": i, "embedding": []float64{0.1, 0.2, 0.3, 0.4, 0.5, 0.6, 0.7, 0.8},
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"object": "list", "model": "graph-embedding", "data": data,
			"usage": map[string]int{"prompt_tokens": 1, "total_tokens": 1},
		})
	}))
	t.Cleanup(provider.Close)
	extra, err := json.Marshal(map[string]string{"base_url": provider.URL})
	if err != nil {
		t.Fatal(err)
	}
	mem := &entity.Memory{
		ID: "mem-graph", Name: "Graph fixture", UserID: tenant, TenantID: tenant,
		EmbdID: "graph-embedding", MemoryType: dao.MemoryTypeFacts, StorageType: "table", Permissions: "me",
	}
	for _, record := range []any{
		mem,
		&entity.TenantModelProvider{ID: "graph-provider", UserID: tenant, TenantID: tenant, ProviderName: "OpenAI-API-Compatible"},
		&entity.TenantModelInstance{ID: "graph-instance", ProviderID: "graph-provider", InstanceName: "graph", APIKey: "fixture-key", Status: "active", Extra: string(extra)},
		&entity.TenantModel{ID: mem.EmbdID, ModelName: mem.EmbdID, ProviderID: "graph-provider", InstanceID: "graph-instance", ModelType: int(entity.ModelTypeEmbedding), Status: "active", Extra: "{}"},
	} {
		if err := dao.DB.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	const occurredAt = "2026-12-22 10:00:00"
	result, err := encodeMemoryExtraction([]extractedMemory{
		{MessageID: 51, MessageType: "memory_facts", ValidAt: occurredAt, Content: "Aurora tests passed.",
			Meta: memoryRowMeta{Entities: []string{"Aurora"}}},
		{MessageID: 52, MessageType: "memory_facts", ValidAt: occurredAt, Content: "Aurora deployed.",
			Meta: memoryRowMeta{Entities: []string{"Aurora"}, CausedBy: []string{"Aurora tests passed."}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	task := &entity.MemoryTask{TaskID: "graph-extraction", MemoryID: mem.ID, SourceID: 50, Extraction: result}
	msg := MemoryMessage{UserID: tenant, AgentID: "agent", SessionID: "session", CreatedAt: occurredAt}
	return mem, task, msg
}

func memoryGraphRecentSearchCount(requests []*enginetypes.SearchRequest) int {
	count := 0
	for _, req := range requests {
		if req.Limit == memoryRecentRowWindow && slices.Contains(req.SelectFields, "invalid_at") {
			count++
		}
	}
	return count
}

func TestStoreMemoryTaskExtractionHonorsWriteLinks(t *testing.T) {
	tenant := "graph-tenant"
	mem, task, msg := setupMemoryGraphExtractionFixture(t, tenant)
	for _, tc := range []struct {
		name         string
		enabled      bool
		wantSearches int
	}{
		{name: "default"},
		{name: "enabled", enabled: true, wantSearches: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &memoryGraphDocEngine{}
			svc := NewMemoryMessageService(NewMemoryService(dao.DB, store,
				WithMemoryConfig(config.MemoryConfig{Graph: config.MemoryGraphConfig{WriteLinks: tc.enabled}})))
			if err := svc.storeMemoryTaskExtraction(serviceTestContext(t, tenant, tenant), task, msg); err != nil {
				t.Fatal(err)
			}
			var facts, entities, links int
			for _, row := range store.inserted {
				switch row["message_type"] {
				case "memory_facts":
					facts++
				case memoryEntityMessageType:
					entities++
				case memoryLinkMessageType:
					links++
				}
			}
			if facts != 2 || entities != 1 || (links > 0) != tc.enabled {
				t.Fatalf("wrote %d facts, %d entities and %d links for memory %s", facts, entities, links, mem.ID)
			}
			if calls := memoryGraphRecentSearchCount(store.searches); calls != tc.wantSearches {
				t.Fatalf("recent searches = %d, want %d", calls, tc.wantSearches)
			}
		})
	}
}
