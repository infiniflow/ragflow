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

//go:build desktop

package syncer

import (
	"context"
	"errors"
	fsconnector "ragflow/internal/syncer/connector/filesystem"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/dao/localsource"
	syncerconnector "ragflow/internal/syncer/connector"
)

// recordLocalSyncSkip persists a runner-level skip into the desktop skip ledger
// and logs a WARN only when the skip is new or changed (never every scan).
func recordLocalSyncSkip(taskContext dao.SyncTaskContext, sd syncerconnector.SourceDocument, code string, skipErr error) {
	if dao.DB == nil {
		return
	}
	rel := sd.Locator
	if rel == "" {
		rel = sd.SemanticIdentifier
	}
	msg := ""
	if skipErr != nil {
		msg = skipErr.Error()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	changed, err := localsource.RecordSkip(ctx, dao.DB, localsource.SkipEntry{
		ConnectorID: taskContext.Connector.ID,
		Rel:         rel,
		ReasonCode:  code,
		Reason:      msg,
		Revision:    sd.Fingerprint,
		Size:        sd.SizeBytes,
	})
	if err != nil {
		common.Warn("local source: record runner skip failed: " + err.Error())
		return
	}
	if changed {
		common.Warn("local source: skipped " + rel + ": " + msg)
	}
}

func isTransientSyncReadErr(err error) bool {
	return errors.Is(err, fsconnector.ErrSourceFileChangedDuringRead)
}
