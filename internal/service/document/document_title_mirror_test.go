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
	"errors"
	"testing"
)

// titleMirrorEngine refuses the first refusals it is told to, then records the title
// mirror, so a test can watch how many attempts a rename spends and which name the
// last one wrote.
type titleMirrorEngine struct {
	*metadataDocEngine
	refusals int
	attempts int
	updates  []map[string]interface{}
}

func (e *titleMirrorEngine) UpdateChunks(_ context.Context, _ map[string]interface{}, newValue map[string]interface{}, _, _ string) error {
	if _, ok := newValue["docnm_kwd"]; !ok {
		// Availability moves come through the same call and are not title mirrors.
		return nil
	}
	e.attempts++
	if e.refusals > 0 {
		e.refusals--
		return errors.New("the engine refused the update")
	}
	e.updates = append(e.updates, newValue)
	return nil
}

func newTitleMirrorEngine(name, kbID string) *titleMirrorEngine {
	return &titleMirrorEngine{metadataDocEngine: newMetadataDocEngine(
		map[string]map[string]interface{}{"doc-1": {"keep": "value"}},
		map[string]string{"doc-1": kbID})}
}

// TestRenameRetriesTheTitleMirrorBeforeReportingFailure pins the retry: a mirror the
// engine refuses twice is written by the third attempt, so a transient refusal never
// reaches the caller.
func TestRenameRetriesTheTitleMirrorBeforeReportingFailure(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)
	insertTestKB(t, "kb-1", "tenant-1", 1, 0, 0)
	insertNamedTestDoc(t, "doc-1", "kb-1", "orig.txt", 0, 0)

	engine := newTitleMirrorEngine("orig.txt", "kb-1")
	engine.refusals = titleMirrorAttempts - 1
	svc := testDocumentService(t)
	svc.docEngine = engine
	ctx := documentTestContext(t.Context())

	name := "renamed.txt"
	if _, code, err := svc.UpdateDatasetDocument(ctx, "kb-1", "doc-1",
		&UpdateDatasetDocumentRequest{Name: &name},
		map[string]bool{"name": true}); err != nil {
		t.Fatalf("rename with a transient refusal = code %d error %v, want the retry to land", code, err)
	}
	if engine.attempts != titleMirrorAttempts {
		t.Fatalf("mirror attempts = %d, want %d", engine.attempts, titleMirrorAttempts)
	}
	if len(engine.updates) != 1 || engine.updates[0]["docnm_kwd"] != name {
		t.Fatalf("mirrored title = %#v, want %q", engine.updates, name)
	}
}
