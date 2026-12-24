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

package migration

import (
	"context"

	"gorm.io/gorm"
)

func init() {
	register("Backfill memory_facts into legacy memory_type bitmasks", backfillMemoryTypeFacts)
}

// legacy notes bits: semantic=0b00010, episodic=0b00100, procedural=0b01000.
// The pipelines were collapsed into memory_facts (0b10000), and a row that only
// carries the old bits decodes to a list with no compile kind: extraction
// returns zero rows and marks the task complete. The bit has to be set or those
// memories can never produce a fact again.
const (
	legacyNotesBits = 0b00010 | 0b00100 | 0b01000
	factsBit        = 0b10000
	rawBit          = 0b00001
)

func backfillMemoryTypeFacts(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	if !db.Migrator().HasTable("memory") {
		return nil
	}
	// Only rows that selected an old notes pipeline and never the facts bit:
	// a raw-only memory must stay raw-only, and a row that already has the bit
	// is left exactly as it is so the step can be replayed.
	return db.Exec(
		"UPDATE memory SET memory_type = ((memory_type & ?) | ?) WHERE (memory_type & ?) = 0 AND (memory_type & ?) <> 0",
		rawBit, factsBit, factsBit, legacyNotesBits,
	).Error
}
