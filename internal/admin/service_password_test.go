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

package admin

import (
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/testutil"
	"strings"
	"testing"
)

func TestChangePasswordReplacesPBKDF2Hash(t *testing.T) {
	db := testutil.SetupTestDB(t, &entity.User{})
	t.Cleanup(testutil.ReplaceDBForTest(t, db))
	// Written by werkzeug: generate_password_hash("correct horse", "pbkdf2:sha256:1000").
	hash := "pbkdf2:sha256:1000$DEIhQB9zVHUV9QW3$1d310a233d5a002d1c2055dfede00480a1817b058acdfa9b5c41cafc823a282e"
	user := &entity.User{ID: "user-id", Email: "registered@example.com", Password: &hash}
	if err := db.Create(user).Error; err != nil {
		t.Fatal(err)
	}

	if err := NewService().ChangePassword(t.Context(), "admin-id", user.Email, "correct horse"); err != nil {
		t.Fatal(err)
	}
	stored, err := dao.NewUserDAO().GetByID(t.Context(), db, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(*stored.Password, "scrypt:") || !common.CheckWerkzeugPassword("correct horse", *stored.Password) {
		t.Errorf("stored hash = %q, want a scrypt hash of the same password", *stored.Password)
	}
}
