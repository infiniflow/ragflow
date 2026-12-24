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
	"mime/multipart"
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/storage"
)

// TestUploadLocalDocumentsHonoursTheRequestedCreationStatus pins doc/306 §8.2's
// "create it disabled" capability where it is actually observable: the row the
// upload writes. The staging path depends on this being a creation-time fact — the
// alternative (create enabled, then disable) leaves a window in which the engine
// serves chunks of a revision no release ever approved, and no assertion after the
// fact can prove that window did not exist.
func TestUploadLocalDocumentsHonoursTheRequestedCreationStatus(t *testing.T) {
	db := setupServiceTestDB(t)
	pushServiceDB(t, db)

	mockStorage := newFakeUploadStorage()
	factory := storage.GetStorageFactory()
	origStorage := factory.GetStorage()
	factory.SetStorage(mockStorage)
	t.Cleanup(func() { factory.SetStorage(origStorage) })

	pipelineID := "pipe-status"
	ensureTestTenantOwner(t, "user-1", "tenant-1")
	valid := string(entity.StatusValid)
	kb := &entity.Knowledgebase{
		ID:           "kb-status",
		TenantID:     "tenant-1",
		CreatedBy:    "user-1",
		Name:         "kb-status",
		ParserID:     "naive",
		PipelineID:   &pipelineID,
		ParserConfig: entity.JSONMap{},
		Status:       &valid,
	}
	if err := dao.DB.Create(kb).Error; err != nil {
		t.Fatalf("insert kb: %v", err)
	}

	ctx := permission.WithIdentity(t.Context(), "user-1", "")
	svc := testDocumentService(t)

	cases := []struct {
		requested string
		want      string
	}{
		{"0", "0"},
		{"1", "1"},
		{"", "1"},
	}
	for _, tc := range cases {
		fh := makeTestFileHeader(t, "file", "status-"+tc.requested+"-doc.txt", []byte("abc"))
		got, errs := svc.UploadLocalDocuments(ctx, kb, []*multipart.FileHeader{fh}, "", nil, tc.requested)
		if len(errs) != 0 {
			t.Fatalf("requested %q: unexpected errs: %v", tc.requested, errs)
		}
		if len(got) != 1 {
			t.Fatalf("requested %q: expected 1 uploaded doc, got %d", tc.requested, len(got))
		}
		docID, _ := got[0]["id"].(string)
		if docID == "" {
			t.Fatalf("requested %q: empty document id", tc.requested)
		}
		stored := &entity.Document{}
		if err := dao.DB.Where("id = ?", docID).First(stored).Error; err != nil {
			t.Fatalf("requested %q: reload document: %v", tc.requested, err)
		}
		if stored.Status == nil {
			t.Fatalf("requested %q: stored status is NULL, want %q", tc.requested, tc.want)
		}
		if *stored.Status != tc.want {
			t.Fatalf("requested %q: stored status = %q, want %q", tc.requested, *stored.Status, tc.want)
		}
	}
}
