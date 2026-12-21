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
	"testing"
)

type resolverFingerprintStore struct {
	DocumentStore
	fingerprints map[string]string
}

func (s resolverFingerprintStore) GetSyncStatesByIDs(_ context.Context, _, _ string, _ []string) (map[string]SyncState, error) {
	states := make(map[string]SyncState, len(s.fingerprints))
	for id, fingerprint := range s.fingerprints {
		states[id] = SyncState{Fingerprint: fingerprint}
	}
	return states, nil
}

func TestDocumentIDResolverUsesChosenDocumentsFingerprint(t *testing.T) {
	oldestLegacyID := Hash128("source")
	legacyID := Hash128("connector:source")
	newID := Hash128("kb:connector:source")
	for _, tc := range []struct {
		name         string
		fingerprints map[string]string
		wantID       string
		wantHash     string
	}{
		{"pending legacy", map[string]string{legacyID: "", newID: "completed-new-hash"}, legacyID, ""},
		{"completed legacy", map[string]string{legacyID: "legacy-hash", newID: "new-hash"}, legacyID, "legacy-hash"},
		{"new document", map[string]string{newID: "new-hash"}, newID, "new-hash"},
		{"missing document", map[string]string{}, newID, ""},
		// Python v0.24.0–v0.25.1 stored documents under Hash128(sourceID) only.
		// The resolver must find that document and not create a duplicate.
		{"oldest legacy (python v0.24.0-v0.25.1)", map[string]string{oldestLegacyID: "old-hash"}, oldestLegacyID, "old-hash"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolver := NewDocumentIDResolver(resolverFingerprintStore{fingerprints: tc.fingerprints})
			got, err := resolver.Resolve(t.Context(), "kb", "connector", "github_connector", "source")
			if err != nil || got.DocID != tc.wantID || got.StoredFingerprint != tc.wantHash {
				t.Fatalf("resolved = %+v, err = %v; want id = %s hash = %q", got, err, tc.wantID, tc.wantHash)
			}
		})
	}
}
