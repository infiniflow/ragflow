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

package dao

import (
	"context"
	"testing"

	"gorm.io/gorm"
)

// scopeConnectorTransactions connects these internal tests to the transaction
// layer, which imports dao, without introducing an import cycle.
type scopeConnectorTransactions struct {
	ScopeSchedule          func(context.Context, *gorm.DB, string) ([]string, error)
	ScheduleFromBeginning  func(context.Context, *gorm.DB, string) ([]string, error)
	ScheduleWithPromoted   func(context.Context, *gorm.DB, string) ([]string, []string, error)
	UpdateConfig           func(context.Context, *gorm.DB, string, map[string]interface{}) error
	Resume                 func(context.Context, *gorm.DB, string, string, string) error
	SetupConnectorDatabase func(*testing.T) *gorm.DB
}

var ScopeConnectorForTest = &scopeConnectorTransactions{}

func (s *scopeConnectorTransactions) ScheduleConnectorTasks(ctx context.Context, db *gorm.DB, id string) ([]string, error) {
	return s.ScopeSchedule(ctx, db, id)
}

func (s *scopeConnectorTransactions) ScheduleConnectorTasksFromBeginning(ctx context.Context, db *gorm.DB, id string) ([]string, error) {
	return s.ScheduleFromBeginning(ctx, db, id)
}

func (s *scopeConnectorTransactions) ScheduleConnectorTasksWithPromoted(ctx context.Context, db *gorm.DB, id string) ([]string, []string, error) {
	return s.ScheduleWithPromoted(ctx, db, id)
}

func (s *scopeConnectorTransactions) UpdateByID(ctx context.Context, db *gorm.DB, id string, updates map[string]interface{}) error {
	return s.UpdateConfig(ctx, db, id, updates)
}

func (s *scopeConnectorTransactions) ResumeFailedSyncTask(ctx context.Context, db *gorm.DB, id, kbID, taskID string) error {
	return s.Resume(ctx, db, id, kbID, taskID)
}
