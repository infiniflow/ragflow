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

package progress

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestStageReportsProcessedRows(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "metadata.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	for _, statement := range []string{
		"CREATE TABLE documents (id INTEGER PRIMARY KEY, migrated BOOLEAN)",
		"INSERT INTO documents VALUES (1, false), (2, false), (3, true)",
	} {
		if err := db.Exec(statement).Error; err != nil {
			t.Fatal(err)
		}
	}

	ticks := make(chan time.Time)
	messages := make(chan string, 3)
	log := func(message string) { messages <- message }
	err = runStage(t.Context(), "Backfill documents", ticks, log, func(ctx context.Context) error {
		if msg := <-messages; msg != "Migration stage Backfill documents started" {
			t.Errorf("unexpected start message %q", msg)
		}

		query := db.WithContext(ctx).Table("documents").Select("id").Where("migrated = ?", false)
		var rows []struct{ ID int }
		result := FindInBatches(query, "documents", &rows, 1, func(batch *gorm.DB, number int) error {
			if number == 2 {
				ticks <- time.Now()
				if msg := <-messages; !strings.Contains(msg, "on documents (1/2 records processed)") {
					t.Errorf("unexpected progress message %q", msg)
				}
			}
			return batch.Table("documents").Where("id = ?", rows[0].ID).Update("migrated", true).Error
		})
		if result.RowsAffected != 2 {
			t.Errorf("read %d rows, want 2", result.RowsAffected)
		}
		return result.Error
	})
	if err != nil {
		t.Fatal(err)
	}
	if msg := <-messages; !strings.Contains(msg, "completed (") || !strings.HasSuffix(msg, " seconds)") {
		t.Errorf("unexpected completion message %q", msg)
	}
}

func TestStageReportsFailure(t *testing.T) {
	migrationErr := errors.New("migration failed")
	var messages []string
	log := func(message string) { messages = append(messages, message) }
	err := runStage(t.Context(), "Failing SQL", nil, log, func(context.Context) error { return migrationErr })
	if !errors.Is(err, migrationErr) {
		t.Fatalf("got error %v, want %v", err, migrationErr)
	}
	if len(messages) != 2 || !strings.Contains(messages[1], "failed (") {
		t.Errorf("unexpected messages %q", messages)
	}
}

func TestStepReportsTimingAndRestoresParent(t *testing.T) {
	ticks := make(chan time.Time)
	messages := make(chan string, 1)
	log := func(message string) { messages <- message }
	expectMessage := func(prefix string) {
		t.Helper()
		if msg := <-messages; !strings.HasPrefix(msg, prefix) {
			t.Errorf("got %q, want prefix %q", msg, prefix)
		}
	}

	const baseline = "Migration stage 000000"
	const schema = baseline + " / Migrate database schema"
	const table = schema + " / table document"
	err := runStage(t.Context(), "000000", ticks, log, func(ctx context.Context) error {
		expectMessage(baseline + " started")
		err := RunStep(ctx, "Migrate database schema", func() error {
			expectMessage(schema + " started")
			err := RunStep(ctx, "table document", func() error {
				expectMessage(table + " started")
				ticks <- time.Now()
				expectMessage(table + " in progress (")
				return nil
			})
			expectMessage(table + " completed (")
			ticks <- time.Now()
			expectMessage(schema + " in progress (")
			return err
		})
		expectMessage(schema + " completed (")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	expectMessage(baseline + " completed (")
}
