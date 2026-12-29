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
	"reflect"
	"testing"
	"time"

	"ragflow/internal/common"

	taskpkg "ragflow/internal/ingestion/task"
)

type stubDocStateSvc struct {
	metaData        map[string]any
	gotDocID        string
	gotKbID         string
	gotChunkNum     int
	gotTokenNum     int
	gotDuration     float64
	setCalled       bool
	incrementCalled bool
	// recorded* capture the metadata field registry call the finalizer makes
	// after a successful metadata write.
	recordedKbID  string
	recordedMeta  map[string]any
	recordedCalls int
	setErr        error
	// conform stands in for the dataset's field contracts.
	conform func(meta map[string]any) map[string]any
}

func (s *stubDocStateSvc) GetDocumentMetadataByID(ctx context.Context, docID string) (map[string]any, error) {
	if s.metaData == nil {
		return make(map[string]any), nil
	}
	return s.metaData, nil
}

func (s *stubDocStateSvc) SetDocumentMetadata(ctx context.Context, docID string, meta map[string]any) error {
	s.setCalled = true
	if s.setErr != nil {
		return s.setErr
	}
	s.metaData = make(map[string]any, len(meta))
	for k, v := range meta {
		s.metaData[k] = v
	}
	return nil
}

func (s *stubDocStateSvc) ConformProducedMetadata(_ context.Context, _ string, meta map[string]any) map[string]any {
	if s.conform != nil {
		return s.conform(meta)
	}
	return meta
}

func (s *stubDocStateSvc) RecordMetadataFieldTypes(ctx context.Context, kbID, tenantID string, meta map[string]any) error {
	s.recordedCalls++
	s.recordedKbID = kbID
	s.recordedMeta = make(map[string]any, len(meta))
	for k, v := range meta {
		s.recordedMeta[k] = v
	}
	return nil
}

// recordingChunkDeleter records what the finalizer asks the engine to delete.
type recordingChunkDeleter struct {
	conditions []map[string]interface{}
	indexNames []string
}

func (d *recordingChunkDeleter) DeleteChunks(_ context.Context, condition map[string]interface{}, baseName, _ string) (int64, error) {
	d.conditions = append(d.conditions, condition)
	d.indexNames = append(d.indexNames, baseName)
	ids, _ := condition["id"].([]string)
	return int64(len(ids)), nil
}

// TestRemoveDroppedChunksDeletesTheRowsAReparseLeftOut pins the second half of a
// re-parse: the chunks the new run did not produce leave the index, so the chunk
// list and retrieval stop showing them. Their history rows stay, so a document
// version recorded before the parse can still bring them back.
func TestRemoveDroppedChunksDeletesTheRowsAReparseLeftOut(t *testing.T) {
	deleter := &recordingChunkDeleter{}
	u := &docStateUpdater{engine: deleter}
	result := &taskpkg.PipelineResult{DocID: "doc-1", KbID: "kb-1", TenantID: "tenant-1"}

	u.removeDroppedChunks(t.Context(), result, []string{"chunk-1", "chunk-2"})

	if len(deleter.conditions) != 1 {
		t.Fatalf("delete calls = %d, want 1", len(deleter.conditions))
	}
	if got := deleter.indexNames[0]; got != "ragflow_tenant-1" {
		t.Fatalf("index = %q, want ragflow_tenant-1", got)
	}
	if got, _ := deleter.conditions[0]["id"].([]string); !reflect.DeepEqual(got, []string{"chunk-1", "chunk-2"}) {
		t.Fatalf("deleted ids = %v", got)
	}

	// Nothing dropped, no tenant and no engine all leave the index alone.
	u.removeDroppedChunks(t.Context(), result, nil)
	u.removeDroppedChunks(t.Context(), &taskpkg.PipelineResult{DocID: "doc-1", KbID: "kb-1"}, []string{"chunk-3"})
	(&docStateUpdater{}).removeDroppedChunks(t.Context(), result, []string{"chunk-4"})
	if len(deleter.conditions) != 1 {
		t.Fatalf("delete calls = %d, want the no-op cases to add none", len(deleter.conditions))
	}
}

func TestDocStateUpdater_PreservesTypedMetadataOnReplacement(t *testing.T) {
	svc := &stubDocStateSvc{metaData: map[string]any{
		"year": float64(2024), "verified": false, "null": nil,
		"tags":    []any{"contract", float64(123)},
		"outline": []any{map[string]any{"title": "Intro", "depth": float64(1)}},
	}}
	u := &docStateUpdater{docSvc: svc}
	u.apply(t.Context(), &taskpkg.PipelineResult{
		DocID: "doc-1", Metadata: map[string]any{
			"author": "Alice", "year": map[string]any{"value": float64(2025)},
		},
	})
	want := map[string]any{
		"author": "Alice", "year": map[string]any{"value": float64(2025)}, "verified": false, "null": nil,
		"tags":    []any{"contract", float64(123)},
		"outline": []any{map[string]any{"title": "Intro", "depth": float64(1)}},
	}
	if !svc.setCalled || !reflect.DeepEqual(svc.metaData, want) {
		t.Fatalf("stored metadata = %#v, want %#v", svc.metaData, want)
	}
}

func (s *stubDocStateSvc) ApplyDocCounts(ctx context.Context, docID, kbID string, chunkNum, tokenNum int, duration float64) error {
	s.incrementCalled = true
	s.gotDocID = docID
	s.gotKbID = kbID
	s.gotChunkNum = chunkNum
	s.gotTokenNum = tokenNum
	s.gotDuration = duration
	return nil
}

func TestDocStateUpdater_NilResultIsNoop(t *testing.T) {
	svc := &stubDocStateSvc{}
	u := &docStateUpdater{docSvc: svc}
	ctx := t.Context()
	u.apply(ctx, nil)
	if svc.setCalled || svc.incrementCalled {
		t.Fatal("nil result must not touch document state")
	}
}

func TestDocStateUpdater_EmptyMetadataSkipsMerge(t *testing.T) {
	svc := &stubDocStateSvc{}
	u := &docStateUpdater{docSvc: svc}
	ctx := t.Context()
	u.apply(ctx, &taskpkg.PipelineResult{DocID: "doc-1", KbID: "kb-1", ChunkCount: 3, TokenConsumption: 100})
	if svc.setCalled {
		t.Fatal("empty metadata must not call SetDocumentMetadata")
	}
	if !svc.incrementCalled {
		t.Fatal("counter must still be bumped")
	}
	if svc.gotChunkNum != 3 || svc.gotTokenNum != 100 {
		t.Fatalf("chunk=%d token=%d, want 3/100", svc.gotChunkNum, svc.gotTokenNum)
	}
}

func TestDocStateUpdater_RecordsMetadataFieldTypesAfterTheWrite(t *testing.T) {
	svc := &stubDocStateSvc{}
	u := &docStateUpdater{docSvc: svc}
	u.apply(t.Context(), &taskpkg.PipelineResult{
		DocID: "doc-1", KbID: "kb-1", TenantID: "tenant-1",
		Metadata: map[string]any{"author": "Alice", "tags": []any{"a"}},
	})
	if svc.recordedCalls != 1 || svc.recordedKbID != "kb-1" {
		t.Fatalf("record calls=%d kb=%q, want one call for kb-1", svc.recordedCalls, svc.recordedKbID)
	}
	if _, ok := svc.recordedMeta["author"]; !ok {
		t.Fatalf("recorded = %#v, want the keys the run wrote", svc.recordedMeta)
	}
}

func TestDocStateUpdater_DoesNotRecordWhenMetadataWriteFails(t *testing.T) {
	svc := &stubDocStateSvc{setErr: errors.New("store down")}
	u := &docStateUpdater{docSvc: svc}
	u.apply(t.Context(), &taskpkg.PipelineResult{
		DocID: "doc-1", KbID: "kb-1", TenantID: "tenant-1",
		Metadata: map[string]any{"author": "Alice"},
	})
	if svc.recordedCalls != 0 {
		t.Fatal("a failed metadata write must not be registered")
	}
}

func TestDocStateUpdater_RecordsBuiltInMetadataFieldTypes(t *testing.T) {
	svc := &stubDocStateSvc{}
	u := &docStateUpdater{docSvc: svc}
	u.apply(t.Context(), &taskpkg.PipelineResult{
		DocID: "doc-1", KbID: "kb-1", TenantID: "tenant-1", DocName: "a.txt",
		AutoMetadataEnabled:   true,
		BuiltInMetadataConfig: []any{map[string]any{"key": "file_name", "type": "string"}},
	})
	if svc.recordedCalls != 1 {
		t.Fatalf("record calls=%d, want the built-in keys recorded once", svc.recordedCalls)
	}
	if _, ok := svc.recordedMeta["file_name"]; !ok {
		t.Fatalf("recorded = %#v, want file_name", svc.recordedMeta)
	}
}

func TestDocStateUpdater_RecordsOnlyTheBuiltInMetadataItWrote(t *testing.T) {
	for name, tc := range map[string]struct {
		config []any
		calls  int
		want   map[string]any
	}{
		"every value refused": {config: []any{map[string]any{"key": "file_name", "type": "string"}}},
		"one value refused": {
			config: []any{map[string]any{"key": "file_name", "type": "string"}, map[string]any{"key": "update_time", "type": "time"}},
			calls:  1, want: map[string]any{"update_time": "2025"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc := &stubDocStateSvc{conform: func(meta map[string]any) map[string]any {
				if _, ok := meta["update_time"]; ok {
					return map[string]any{"update_time": "2025"}
				}
				return nil
			}}
			u := &docStateUpdater{docSvc: svc}
			_ = u.apply(t.Context(), &taskpkg.PipelineResult{
				DocID: "doc-1", KbID: "kb-1", TenantID: "tenant-1", DocName: "a.txt",
				AutoMetadataEnabled: true, BuiltInMetadataConfig: tc.config,
			})
			if svc.recordedCalls != tc.calls || !reflect.DeepEqual(svc.recordedMeta, tc.want) {
				t.Fatalf("calls = %d, recorded = %#v, want %d and %#v", svc.recordedCalls, svc.recordedMeta, tc.calls, tc.want)
			}
		})
	}
}

func TestDocStateUpdater_MergesNewKeys(t *testing.T) {
	svc := &stubDocStateSvc{metaData: map[string]any{"existing": "old"}}
	u := &docStateUpdater{docSvc: svc}
	ctx := t.Context()
	u.apply(ctx, &taskpkg.PipelineResult{DocID: "doc-1", Metadata: map[string]any{"new_key": "value"}, ChunkCount: 1, TokenConsumption: 10})
	if svc.metaData["existing"] != "old" {
		t.Errorf("existing key should be preserved: got %q", svc.metaData["existing"])
	}
	if svc.metaData["new_key"] != "value" {
		t.Errorf("new_key = %q, want \"value\"", svc.metaData["new_key"])
	}
}

func TestDocStateUpdater_ReplacesExistingKey(t *testing.T) {
	svc := &stubDocStateSvc{metaData: map[string]any{"author": "Alice"}}
	u := &docStateUpdater{docSvc: svc}
	ctx := t.Context()
	u.apply(ctx, &taskpkg.PipelineResult{DocID: "doc-1", Metadata: map[string]any{"author": "Bob"}, ChunkCount: 1, TokenConsumption: 10})
	if svc.metaData["author"] != "Bob" {
		t.Errorf("new value must replace existing key: got %q", svc.metaData["author"])
	}
}

func TestDocStateUpdater_ReplacesListValues(t *testing.T) {
	svc := &stubDocStateSvc{metaData: map[string]any{"people": []string{"关羽", "张辽"}}}
	u := &docStateUpdater{docSvc: svc}
	ctx := t.Context()
	u.apply(ctx, &taskpkg.PipelineResult{
		DocID:      "doc-1",
		Metadata:   map[string]any{"people": []string{"张辽", "刘备"}},
		ChunkCount: 1, TokenConsumption: 10,
	})
	got, ok := svc.metaData["people"].([]string)
	if !ok {
		t.Fatalf("people should be []string, got %T", svc.metaData["people"])
	}
	want := []string{"张辽", "刘备"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("people=%v, want replacement %v", got, want)
	}
}

func TestDocStateUpdater_NewValuesReplaceStoredValues(t *testing.T) {
	tests := []struct {
		name              string
		stored, extracted any
	}{
		{"number", float64(2024), float64(2025)},
		{"false", true, false},
		{"zero", float64(42), float64(0)},
		{"null", "old", nil},
		{"object to scalar", map[string]any{"x": 1}, "new"},
		{"scalar to object", "old", map[string]any{"x": 2}},
		{"structured list to scalar", []any{1, 2}, float64(42)},
		{"scalar to structured list", "old", []any{1, 2}},
		{"structured list", []any{1, 2}, []any{3, false}},
		{"object", map[string]any{"x": 1}, map[string]any{"x": 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &stubDocStateSvc{metaData: map[string]any{"key": tt.stored, "keep": false}}
			u := &docStateUpdater{docSvc: svc}
			u.apply(t.Context(), &taskpkg.PipelineResult{
				DocID: "doc-1", Metadata: map[string]any{"key": tt.extracted},
			})
			want := map[string]any{"key": tt.extracted, "keep": false}
			if !svc.setCalled || !reflect.DeepEqual(svc.metaData, want) {
				t.Fatalf("stored metadata = %#v, want %#v", svc.metaData, want)
			}
		})
	}
}

func TestDocStateUpdater_IncrementArgs(t *testing.T) {
	svc := &stubDocStateSvc{}
	u := &docStateUpdater{docSvc: svc}
	ctx := t.Context()
	u.apply(ctx, &taskpkg.PipelineResult{DocID: "doc-1", KbID: "kb-1", ChunkCount: 10, TokenConsumption: 100})
	if svc.gotDocID != "doc-1" || svc.gotKbID != "kb-1" {
		t.Fatalf("docID=%q kbID=%q, want doc-1/kb-1", svc.gotDocID, svc.gotKbID)
	}
	if svc.gotChunkNum != 10 || svc.gotTokenNum != 100 {
		t.Fatalf("chunk=%d token=%d, want 10/100", svc.gotChunkNum, svc.gotTokenNum)
	}
	if svc.gotDuration != 0 {
		t.Fatalf("duration=%f, want 0", svc.gotDuration)
	}
}

func TestDocStateUpdater_AppliesBuiltInMetadata(t *testing.T) {
	svc := &stubDocStateSvc{metaData: map[string]any{"category": "finance"}}
	u := &docStateUpdater{docSvc: svc}
	ctx := t.Context()
	u.apply(ctx, &taskpkg.PipelineResult{
		DocID:               "doc-1",
		DocName:             "annual-report.pdf",
		AutoMetadataEnabled: true,
		BuiltInMetadataConfig: []any{
			map[string]any{"key": "update_time", "type": "time"},
			map[string]any{"key": "file_name", "type": "string"},
		},
		ChunkCount: 1, TokenConsumption: 10,
	})
	if svc.metaData["file_name"] != "annual-report.pdf" {
		t.Errorf("file_name = %v, want annual-report.pdf", svc.metaData["file_name"])
	}
	updateTime, ok := svc.metaData["update_time"].(string)
	if !ok {
		t.Fatalf("update_time = %T, want string", svc.metaData["update_time"])
	}
	// The field is declared time, so the value lands in the shape the metadata
	// index maps as a date - the same shape an edit of the field is normalized
	// to. Anything else would leave one field holding two spellings and mapped
	// as text.
	if _, err := time.Parse("2006-01-02T15:04:05", updateTime); err != nil {
		t.Errorf("update_time = %q, want the 2006-01-02T15:04:05 time shape", updateTime)
	}
	if normalized, ok := common.NormalizeMetadataTimeValue(updateTime); !ok || normalized != updateTime {
		t.Errorf("update_time = %q is not the shape a time value is stored in (normalized %q, ok=%v)", updateTime, normalized, ok)
	}
	if svc.metaData["category"] != "finance" {
		t.Errorf("existing metadata must be preserved: category = %v", svc.metaData["category"])
	}
}

func TestBuiltInUpdateTimeFollowsTheDeclaredType(t *testing.T) {
	// A field declared time is stored in the one shape the metadata index maps
	// as a date; a field nothing declares keeps the historical space-separated
	// shape, because no contract describes it and the run must not be the one to
	// change what the store already holds.
	declared := builtInUpdateTime(map[string]any{"key": "update_time", "type": "time"})
	if _, err := time.Parse("2006-01-02T15:04:05", declared); err != nil {
		t.Fatalf("declared update_time = %q, want 2006-01-02T15:04:05", declared)
	}
	if normalized, ok := common.NormalizeMetadataTimeValue(declared); !ok || normalized != declared {
		t.Fatalf("declared update_time = %q is not the stored time shape (normalized %q, ok=%v)", declared, normalized, ok)
	}

	undeclared := builtInUpdateTime(map[string]any{"key": "update_time"})
	if _, err := time.Parse("2006-01-02 15:04:05", undeclared); err != nil {
		t.Fatalf("undeclared update_time = %q, want the historical 2006-01-02 15:04:05 shape", undeclared)
	}
}

func TestDocStateUpdater_BuiltInMetadataGatedOff(t *testing.T) {
	svc := &stubDocStateSvc{metaData: map[string]any{}}
	u := &docStateUpdater{docSvc: svc}
	ctx := t.Context()
	u.apply(ctx, &taskpkg.PipelineResult{
		DocID:                 "doc-1",
		DocName:               "annual-report.pdf",
		AutoMetadataEnabled:   false,
		BuiltInMetadataConfig: []any{map[string]any{"key": "file_name", "type": "string"}},
		ChunkCount:            1, TokenConsumption: 10,
	})
	if _, ok := svc.metaData["file_name"]; ok {
		t.Errorf("built-in metadata must not be applied when auto-metadata is disabled: %v", svc.metaData)
	}
}

func TestDocStateUpdater_BuiltInMetadataOverwritesExisting(t *testing.T) {
	svc := &stubDocStateSvc{metaData: map[string]any{
		"update_time": []any{float64(2020)},
		"file_name":   map[string]any{"old": true},
		"keep":        false,
	}}
	u := &docStateUpdater{docSvc: svc}
	ctx := t.Context()
	u.apply(ctx, &taskpkg.PipelineResult{
		DocID:               "doc-1",
		DocName:             "annual-report.pdf",
		AutoMetadataEnabled: true,
		BuiltInMetadataConfig: []any{
			map[string]any{"key": "update_time", "type": "time"},
			map[string]any{"key": "file_name", "type": "string"},
		},
		ChunkCount: 1, TokenConsumption: 10,
	})
	if svc.metaData["update_time"] == "2020-01-01 00:00:00" {
		t.Errorf("built-in update_time must overwrite the stored value: %v", svc.metaData["update_time"])
	}
	if _, ok := svc.metaData["update_time"].(string); !ok {
		t.Fatalf("update_time = %T, want string", svc.metaData["update_time"])
	}
	if svc.metaData["file_name"] != "annual-report.pdf" || svc.metaData["keep"] != false {
		t.Fatalf("built-in fields must overwrite structures and retain other keys: %#v", svc.metaData)
	}
}

func TestDocStateUpdater_BuiltInMetadataEmptyConfig(t *testing.T) {
	svc := &stubDocStateSvc{metaData: map[string]any{}}
	u := &docStateUpdater{docSvc: svc}
	ctx := t.Context()
	u.apply(ctx, &taskpkg.PipelineResult{
		DocID: "doc-1", DocName: "annual-report.pdf",
		AutoMetadataEnabled: true,
		ChunkCount:          1, TokenConsumption: 10,
	})
	if len(svc.metaData) != 0 {
		t.Errorf("empty built-in config must be a no-op, got %v", svc.metaData)
	}
}

func TestDocStateUpdater_BuiltInNotWrittenWhenEnabledFalse(t *testing.T) {
	svc := &stubDocStateSvc{metaData: map[string]any{}}
	u := &docStateUpdater{docSvc: svc}
	ctx := t.Context()
	u.apply(ctx, &taskpkg.PipelineResult{
		DocID:               "doc-1",
		DocName:             "report.pdf",
		AutoMetadataEnabled: false,
		BuiltInMetadataConfig: []any{
			map[string]any{"key": "file_name", "type": "string"},
			map[string]any{"key": "update_time", "type": "time"},
		},
		Metadata:         map[string]any{"author": "Alice"},
		ChunkCount:       1,
		TokenConsumption: 1,
	})
	if _, ok := svc.metaData["file_name"]; ok {
		t.Fatalf("built_in must not be written when enabled=false, got %v", svc.metaData)
	}
	if _, ok := svc.metaData["update_time"]; ok {
		t.Fatalf("built_in must not be written when enabled=false, got %v", svc.metaData)
	}
	if svc.metaData["author"] != "Alice" {
		t.Fatalf("custom metadata should still be written even when built_in is off, got %v", svc.metaData)
	}
}

func TestDocStateUpdater_ManagedMetadataClearsStaleKeysAndPreservesUserFields(t *testing.T) {
	t.Run("re-parse removes stale managed keys and keeps user fields", func(t *testing.T) {
		svc := &stubDocStateSvc{metaData: map[string]any{
			"highest_degree":        "硕士",
			"work_experience_years": 6.0,
			"skills":                []string{"Go", "OldSkill"},
			"interview_stage":       "二面",
		}}
		u := &docStateUpdater{docSvc: svc}
		u.apply(t.Context(), &taskpkg.PipelineResult{
			DocID: "doc-1",
			Metadata: map[string]any{
				"highest_degree": "硕士",
				"skills":         []string{"Go", "Rust"},
			},
			ManagedMetadataKeys: []string{"highest_degree", "work_experience_years", "skills", "certificates"},
		})
		if !svc.setCalled {
			t.Fatal("expected SetDocumentMetadata to be called")
		}
		if _, exists := svc.metaData["work_experience_years"]; exists {
			t.Fatalf("stale work_experience_years must be deleted on re-parse, got %#v", svc.metaData)
		}
		if svc.metaData["interview_stage"] != "二面" {
			t.Fatalf("user-maintained interview_stage must be preserved, got %#v", svc.metaData)
		}
		if !reflect.DeepEqual(svc.metaData["skills"], []string{"Go", "Rust"}) {
			t.Fatalf("skills = %#v, want [Go Rust]", svc.metaData["skills"])
		}
	})

	t.Run("all-empty re-parse still cleans stale managed keys", func(t *testing.T) {
		svc := &stubDocStateSvc{metaData: map[string]any{
			"work_experience_years": 5.0,
			"interview_stage":       "终面",
		}}
		u := &docStateUpdater{docSvc: svc}
		u.apply(t.Context(), &taskpkg.PipelineResult{
			DocID:               "doc-1",
			Metadata:            nil,
			ManagedMetadataKeys: []string{"work_experience_years", "highest_degree"},
		})
		if !svc.setCalled {
			t.Fatal("expected SetDocumentMetadata to be called when stale managed keys exist")
		}
		if _, exists := svc.metaData["work_experience_years"]; exists {
			t.Fatalf("stale managed key must be cleared even when Metadata is empty: %#v", svc.metaData)
		}
		if svc.metaData["interview_stage"] != "终面" {
			t.Fatalf("user-maintained key lost: %#v", svc.metaData)
		}
	})
}

func TestDocStateUpdater_HoldsProducedValuesToTheContract(t *testing.T) {
	// The value the contract refuses must neither be stored nor recorded, and the
	// stored value of a field the run does not manage stays.
	svc := &stubDocStateSvc{
		metaData: map[string]any{"owner": "alice"},
		conform: func(meta map[string]any) map[string]any {
			kept := map[string]any{}
			for key, value := range meta {
				if key != "status" {
					kept[key] = value
				}
			}
			return kept
		},
	}
	(&docStateUpdater{docSvc: svc}).apply(t.Context(), &taskpkg.PipelineResult{
		DocID: "doc-1", KbID: "kb-1", Metadata: map[string]any{"status": "archived", "year": 2025.0},
	})
	if want := map[string]any{"owner": "alice", "year": 2025.0}; !reflect.DeepEqual(svc.metaData, want) {
		t.Fatalf("stored = %#v, want %#v", svc.metaData, want)
	}
	if want := map[string]any{"year": 2025.0}; !reflect.DeepEqual(svc.recordedMeta, want) {
		t.Fatalf("recorded = %#v, want %#v", svc.recordedMeta, want)
	}
}
