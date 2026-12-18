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

// The version schema and the write intent tables are enterprise tables: the
// community build carries neither. The step is registered here all the same, so
// both editions report the same highest version - otherwise a database migrated
// by the enterprise build looks newer than a community binary and startup
// refuses it with "application database version ... is older than database
// version ...".
func init() {
	register("Backfill the dataset version schema and create the write intent tables", skipVersionSchemaBackfill)
}

func skipVersionSchemaBackfill(context.Context, *gorm.DB) error {
	return nil
}
