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

package entity

// Memory memory model
type Memory struct {
	ID           string  `gorm:"column:id;primaryKey;size:32" json:"id"`
	Name         string  `gorm:"column:name;size:128;not null" json:"name"`
	Avatar       *string `gorm:"column:avatar;type:longtext" json:"avatar,omitempty"`
	UserID       string  `gorm:"column:user_id;size:32;not null;default:'';index" json:"user_id"`
	TenantID     string  `gorm:"column:tenant_id;size:32;not null;index" json:"tenant_id"`
	MemoryType   int64   `gorm:"column:memory_type;default:1;index" json:"memory_type"`
	StorageType  string  `gorm:"column:storage_type;size:32;not null;default:table;index" json:"storage_type"`
	EmbdID       string  `gorm:"column:embd_id;size:128;not null" json:"embd_id"`
	TenantEmbdID *string `gorm:"column:tenant_embd_id;size:35;index" json:"tenant_embd_id,omitempty"`
	LLMID        string  `gorm:"column:llm_id;size:128;not null" json:"llm_id"`
	TenantLLMID  *string `gorm:"column:tenant_llm_id;size:35;index" json:"tenant_llm_id,omitempty"`
	// DecisionID is the optional decision model. It does two jobs: it
	// pre-filters consolidation (each row classified as new knowledge, a
	// restatement, a contradiction or chatter) and it reranks recall. It is a
	// `decision` model, not a chat model — the endpoint answers with label
	// probabilities, which is what both jobs need.
	DecisionID       *string `gorm:"column:decision_id;size:256" json:"decision_id,omitempty"`
	TenantDecisionID *string `gorm:"column:tenant_decision_id;size:35;index" json:"tenant_decision_id,omitempty"`
	// RerankID is the optional reranking model used when no decision model is
	// configured. Setting both is not an error: the decision model wins.
	RerankID           *string `gorm:"column:rerank_id;size:128" json:"rerank_id,omitempty"`
	TenantRerankID     *string `gorm:"column:tenant_rerank_id;size:35;index" json:"tenant_rerank_id,omitempty"`
	Permissions        string  `gorm:"column:permissions;size:16;not null;default:me;index" json:"permissions"`
	Description        *string `gorm:"column:description;type:longtext" json:"description,omitempty"`
	MemorySize         int64   `gorm:"column:memory_size;default:5242880;not null" json:"memory_size"`
	ForgettingPolicy   string  `gorm:"column:forgetting_policy;size:32;not null;default:FIFO" json:"forgetting_policy"`
	Temperature        float64 `gorm:"column:temperature;default:0.5;not null" json:"temperature"`
	SystemPrompt       *string `gorm:"column:system_prompt;type:longtext" json:"system_prompt,omitempty"`
	UserPrompt         *string `gorm:"column:user_prompt;type:longtext" json:"user_prompt,omitempty"`
	OperatorPermission int32   `gorm:"-" json:"operator_permission,omitempty"`
	BaseModel
}

// TableName specify table name
func (Memory) TableName() string {
	return "memory"
}

// MemoryListItem represents a memory record with owner name from JOIN query.
// Uses struct embedding to extend Memory struct with owner_name from user table JOIN.
// Note: MemoryType is kept as int64 from Memory embedding; conversion to []string
// happens in the Service layer via CreateMemoryResponse.
type MemoryListItem struct {
	Memory
	OwnerName *string `json:"owner_name,omitempty"`
}
