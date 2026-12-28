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

package document

import (
	"testing"

	"gorm.io/gorm"
)

// documentIntentTestModels adds no tables: this build keeps no write-intent
// tables (their row types are enterprise-only), so its fixtures cannot migrate
// what it never writes.
func documentIntentTestModels() []interface{} { return nil }

// testPendingProjectionIntents is always zero here: no intent row can exist
// without the enterprise tables, so a test asserting "nothing is pending" needs
// no query.
func testPendingProjectionIntents(*testing.T, *gorm.DB) int64 { return 0 }
