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

package connector

import "testing"

// firstSyncBatch opens a sync session and returns the documents of its first batch.
func firstSyncBatch(t *testing.T, connector Connector, request SyncRequest) []SourceDocument {
	t.Helper()
	session, err := connector.OpenSync(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	batch, err := session.NextBatch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return batch.Documents
}
