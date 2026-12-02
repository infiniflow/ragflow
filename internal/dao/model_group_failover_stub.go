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

package dao

import (
	"context"

	"ragflow/internal/entity"

	"gorm.io/gorm"
)

// MarkGroupMemberInactive is unsupported in the community edition: model
// groups are enterprise-only, so a gp- reference never resolves and shared
// callers never reach the failover flip. It reports false — nothing was
// retired.
func MarkGroupMemberInactive(_ context.Context, _ *gorm.DB, _, _, _ string, _ entity.ModelType) (bool, error) {
	return false, nil
}

// MarkModelMemberInactive is unsupported in the community edition: there are
// no group memberships to retire. Reports false — nothing was flipped.
func MarkModelMemberInactive(_ context.Context, _ *gorm.DB, _, _ string, _ entity.ModelType) (bool, error) {
	return false, nil
}
