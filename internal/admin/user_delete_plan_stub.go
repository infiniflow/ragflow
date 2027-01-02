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

package admin

import (
	"context"
	"gorm.io/gorm"
	"ragflow/internal/engine"
)

func addEditionDeletionRows(*userDeletionPlan, *userDeletionData, string, []string, []string, []string, []string) {
}

func editionUserIndices(string) []string             { return nil }
func validateEditionDeletion(*gorm.DB, string) error { return nil }
func canKeepUserAccount() bool                       { return false }

func deleteEditionUserHistory(context.Context, engine.DocEngine, *userDeletionData) error { return nil }

func resetEditionIdentity(*gorm.DB, *userDeletionData, *userDeletionPlan) error { return nil }

func editionScopedUserIndices(string) []deletionIndexScope { return nil }
