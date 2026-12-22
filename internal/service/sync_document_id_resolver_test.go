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

func (s resolverFingerprintStore) GetSyncStatesByIDs(_ context.Context, _, _ string, ids []string) (map[string]SyncState, error) {
	requested := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		requested[id] = struct{}{}
	}
	states := make(map[string]SyncState, len(ids))
	for id, fingerprint := range s.fingerprints {
		if _, ok := requested[id]; ok {
			states[id] = SyncState{Fingerprint: fingerprint}
		}
	}
	return states, nil
}

func TestDocumentIDResolverUsesChosenDocumentsFingerprint(t *testing.T) {
	oldestLegacyID := Hash128("source")
	legacyID := Hash128("connector:source")
	newID := Hash128("kb:connector:source")
	for _, tc := range []struct {
		name            string
		fingerprints    map[string]string
		wantID          string
		wantHash        string
		wantObsoleteIDs []string
	}{
		{"pending legacy", map[string]string{legacyID: "", newID: "completed-new-hash"}, legacyID, "", []string{newID}},
		{"completed legacy", map[string]string{legacyID: "legacy-hash", newID: "new-hash"}, legacyID, "legacy-hash", []string{newID}},
		{"new document", map[string]string{newID: "new-hash"}, newID, "new-hash", nil},
		{"missing document", map[string]string{}, newID, "", nil},
		{"oldest legacy (python v0.24.0-v0.25.1)", map[string]string{oldestLegacyID: "old-hash"}, oldestLegacyID, "old-hash", nil},
		{"oldest legacy with current duplicate", map[string]string{oldestLegacyID: "old-hash", newID: "new-hash"}, oldestLegacyID, "old-hash", []string{newID}},
		{"all three schemes exist", map[string]string{oldestLegacyID: "old-hash", legacyID: "legacy-hash", newID: "new-hash"}, oldestLegacyID, "old-hash", []string{legacyID, newID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolver := NewDocumentIDResolver(resolverFingerprintStore{fingerprints: tc.fingerprints})
			got, err := resolver.Resolve(t.Context(), "kb", "connector", "github_connector", "source")
			if err != nil || got.DocID != tc.wantID || got.StoredFingerprint != tc.wantHash {
				t.Fatalf("resolved = %+v, err = %v; want id = %s hash = %q", got, err, tc.wantID, tc.wantHash)
			}
			if len(got.ObsoleteIDs) != len(tc.wantObsoleteIDs) {
				t.Fatalf("ObsoleteIDs = %v, want %v", got.ObsoleteIDs, tc.wantObsoleteIDs)
			}
			for i, id := range got.ObsoleteIDs {
				if id != tc.wantObsoleteIDs[i] {
					t.Fatalf("ObsoleteIDs[%d] = %s, want %s", i, id, tc.wantObsoleteIDs[i])
				}
			}
		})
	}
}
