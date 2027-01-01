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

//go:build !ee

package entity

// IsChunkObject reports whether a chunk field holds a metadata object.
func IsChunkObject(key string) bool { return key == "extra" }

// NormalizeChunkMetadata converts a stored row to the logical chunk shape.
func NormalizeChunkMetadata(row map[string]any) error { return DecodeStoredChunkExtra(row) }

// Tenant permission bits. The OSS build only ships the built-in tenant roles,
// so these are accepted by shared call sites and never granted.
const (
	TenantPermissionManageMembers int32 = 1 << iota
	TenantPermissionManageRoles
	TenantPermissionOwner
)

// CodexThreadMap is the mode 8 session -> Codex thread table. The OSS build has
// no mode 8, so the model is declared (the shared migration list registers it)
// but no OSS code path ever reads or writes it.
type CodexThreadMap struct {
	TenantID  string `gorm:"column:tenant_id;primaryKey;size:64" json:"tenant_id"`
	SessionID string `gorm:"column:session_id;primaryKey;size:64" json:"session_id"`
	ThreadID  string `gorm:"column:thread_id;size:64;not null" json:"thread_id"`
}

func (CodexThreadMap) TableName() string { return "codex_thread_map" }
