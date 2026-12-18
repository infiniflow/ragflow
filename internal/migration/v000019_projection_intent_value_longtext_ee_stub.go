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

package migration

import (
	"context"

	"gorm.io/gorm"
)

// document_projection_intent is an enterprise table: the community build never
// writes an intent, so it has no value column to widen. The step is registered
// here all the same, so both editions report the same highest version - a
// database migrated by the enterprise build would otherwise look newer than a
// community binary and startup would refuse it.
func init() {
	register("Widen projection intent values for whole-row graph edits", skipProjectionIntentValueWiden)
}

func skipProjectionIntentValueWiden(context.Context, *gorm.DB) error {
	return nil
}
