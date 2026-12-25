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
	"testing"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
)

func TestChatServiceListChatFiltersCountsOwners(t *testing.T) {
	db := setupServiceTestDB(t)
	if err := db.AutoMigrate(&entity.Chat{}); err != nil {
		t.Fatalf("migrate chat: %v", err)
	}
	pushServiceDB(t, db)

	status := string(entity.StatusValid)
	if err := dao.DB.Create(&entity.User{ID: "user-1", Nickname: "Alice", Status: &status}).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	for _, id := range []string{"chat-1", "chat-2"} {
		name := id
		if err := dao.DB.Create(&entity.Chat{
			ID:           id,
			UserID:       "user-1",
			TenantID:     "user-1",
			Name:         &name,
			LLMID:        "llm",
			LLMSetting:   entity.JSONMap{},
			PromptType:   "simple",
			PromptConfig: entity.JSONMap{},
			KBIDs:        entity.JSONSlice{},
			Status:       &status,
		}).Error; err != nil {
			t.Fatalf("create chat %s: %v", id, err)
		}
	}

	ctx := serviceTestContext(t, "user-1", "user-1")
	filters, err := NewChatService().ListChatFilters(ctx)
	if err != nil {
		t.Fatalf("ListChatFilters: %v", err)
	}
	if filters.Total != 2 || len(filters.Filter.Owner) != 1 {
		t.Fatalf("filters = %+v, want total=2 and one owner", filters)
	}
	owner := filters.Filter.Owner[0]
	if owner.ID != "user-1" || owner.Label != "Alice" || owner.Count != 2 {
		t.Fatalf("owner filter = %+v, want user-1/Alice/2", owner)
	}

	list, err := NewChatService().ListChats(ctx, "1", "", "", "", 0, 0, nil, []string{"user-1"}, 0)
	if err != nil {
		t.Fatalf("ListChats: %v", err)
	}
	if list.Total != 2 || len(list.Chats) != 2 {
		t.Fatalf("owner filter returned total=%d rows=%d, want 2", list.Total, len(list.Chats))
	}
}
