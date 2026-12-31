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
	"errors"
	"testing"

	"ragflow/internal/service"
)

// A folder holds files that are not documents. The sink must report that as its
// own outcome, so the sync can skip the file and keep going: a plain error is
// what made one .yaml stop a whole folder from being indexed.
func TestSyncDocumentUnsupportedTypeIsReportedAsSuch(t *testing.T) {
	svc, store, kb := setupReferenceSyncTest(t)

	input := referenceUpsertInput(kb, "config.yaml", "1000:11")
	input.SourceDocument.SemanticIdentifier = "config.yaml"
	input.SourceDocument.Extension = ".yaml"

	_, err := svc.Upsert(t.Context(), input)
	if !errors.Is(err, service.ErrUnsupportedDocumentType) {
		t.Fatalf("upsert of config.yaml = %v, want ErrUnsupportedDocumentType", err)
	}
	if wrote := len(store.objects); wrote != 0 {
		t.Fatalf("unsupported file wrote %d objects to storage", wrote)
	}
}
