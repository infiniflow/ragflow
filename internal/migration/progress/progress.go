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
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"ragflow/internal/common"
)

type reporterKey struct{}

type reporter struct {
	mu      sync.Mutex
	current *stage
	log     func(string)
}

type stage struct {
	name    string
	started time.Time
	rows    atomic.Pointer[Rows]
}

// RunStage logs the start, elapsed time, and outcome of a migration stage.
func RunStage(ctx context.Context, name string, run func(context.Context) error) error {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	return runStage(ctx, name, ticker.C, func(message string) { common.Info(message) }, run)
}

func runStage(ctx context.Context, name string, ticks <-chan time.Time, log func(string), run func(context.Context) error) error {
	report := &reporter{log: log}
	ctx = context.WithValue(ctx, reporterKey{}, report)
	done := make(chan struct{})
	stopped := make(chan struct{})
	defer func() {
		close(done)
		<-stopped
	}()
	go func() {
		defer close(stopped)
		for {
			select {
			case <-ticks:
				report.logProgress()
			case <-done:
				return
			}
		}
	}()
	return report.run("Migration stage "+name, func() error { return run(ctx) })
}

// RunStep times a synchronous step within the current migration stage.
func RunStep(ctx context.Context, name string, run func() error) error {
	report, _ := ctx.Value(reporterKey{}).(*reporter)
	if report == nil {
		return run()
	}
	return report.run(name, run)
}

func (r *reporter) run(name string, run func() error) error {
	r.mu.Lock()
	parent := r.current
	if parent != nil {
		name = parent.name + " / " + name
	}
	current := &stage{name: name, started: time.Now()}
	r.current = current
	r.log(current.name + " started")
	r.mu.Unlock()

	outcome := ""
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.current = parent
		if outcome != "" {
			r.log(fmt.Sprintf("%s %s (%.3f seconds)", current.name, outcome, time.Since(current.started).Seconds()))
		}
	}()
	err := run()
	outcome = "completed"
	if err != nil {
		outcome = "failed"
	}
	return err
}

func (r *reporter) logProgress() {
	r.mu.Lock()
	defer r.mu.Unlock()
	current := r.current
	if current == nil {
		return
	}
	message := fmt.Sprintf("%s in progress (%.3f seconds)", current.name, time.Since(current.started).Seconds())
	if rows := current.rows.Load(); rows != nil {
		count := common.FormatNumber(rows.processed.Load())
		if total := rows.total.Load(); total >= 0 {
			count += "/" + common.FormatNumber(total)
		}
		message += fmt.Sprintf(" on %s (%s records processed)", rows.table, count)
	}
	r.log(message)
}

// Rows tracks the rows processed by one pass over a table.
type Rows struct {
	stage     *stage
	table     string
	processed atomic.Int64
	total     atomic.Int64
}

// TrackRows counts the rows matching query before the migration changes them.
// A failed count leaves the total unknown. Without a stage, no count is made.
func TrackRows(query *gorm.DB, table string) *Rows {
	report, _ := query.Statement.Context.Value(reporterKey{}).(*reporter)
	if report == nil {
		return nil
	}
	report.mu.Lock()
	current := report.current
	report.mu.Unlock()
	if current == nil {
		return nil
	}
	rows := &Rows{stage: current, table: table}
	rows.total.Store(-1)
	current.rows.Store(rows)
	var total int64
	count := func() error {
		return query.Session(&gorm.Session{}).Select("*").Count(&total).Error
	}
	var err error
	if _, inTransaction := query.Statement.ConnPool.(gorm.TxCommitter); inTransaction && query.Dialector.Name() == "postgres" {
		// Roll back a failed diagnostic count without aborting the migration transaction.
		err = query.Session(&gorm.Session{NewDB: true}).Transaction(func(*gorm.DB) error { return count() })
	} else {
		err = count()
	}
	if err == nil {
		rows.total.Store(total)
	}
	return rows
}

// Add records work completed on a batch.
func (rows *Rows) Add(count int64) {
	if rows != nil {
		rows.processed.Add(count)
	}
}

// Close clears the active table when the pass ends.
func (rows *Rows) Close() {
	if rows != nil {
		rows.stage.rows.CompareAndSwap(rows, nil)
	}
}

// FindInBatches tracks each batch after its migration callback succeeds.
func FindInBatches(query *gorm.DB, table string, dest any, batchSize int, run func(*gorm.DB, int) error) *gorm.DB {
	rows := TrackRows(query, table)
	defer rows.Close()
	return query.FindInBatches(dest, batchSize, func(batch *gorm.DB, number int) error {
		count := batch.RowsAffected
		if err := run(batch, number); err != nil {
			return err
		}
		rows.Add(count)
		return nil
	})
}
