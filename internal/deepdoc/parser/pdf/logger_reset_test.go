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

//go:build manual

package pdf

import (
	"testing"

	"ragflow/internal/common"
)

// restoreLoggerGlobals snapshots the process-wide logger state and reinstalls
// it when t completes. common.InitLogger overwrites common.Logger, common.Sugar
// and the shared log level, so a test that calls it would otherwise leak that
// state into later tests in the same manual-tier binary.
func restoreLoggerGlobals(t *testing.T) {
	t.Helper()
	prevLogger, prevSugar := common.Logger, common.Sugar
	var prevLevel string
	if common.Logger != nil {
		prevLevel = common.GetLogLevel()
	}
	t.Cleanup(func() {
		common.Logger = prevLogger
		common.Sugar = prevSugar
		if prevLogger != nil {
			_ = common.SetLogLevel(prevLevel)
		}
	})
}
