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
	register("Normalize MonkeyOCR parser configs", normalizeMonkeyOCRParserConfigs)
}

// normalizeMonkeyOCRParserConfigs applies the unified PDF contract to stored
// setups again, so databases already past the MinerU migration also move
// MonkeyOCR / MonkeyOCRv2 selectors onto parse_method + layout_recognizer.
// normalizePDFSetup is idempotent, so an already-normalized row is unchanged.
func normalizeMonkeyOCRParserConfigs(ctx context.Context, db *gorm.DB) error {
	return normalizeMineruParserConfigs(ctx, db)
}
