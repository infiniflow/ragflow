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

package knowledge_compile

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/entity"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrClaimTokenMismatch is returned by Ack/TouchClaim when the supplied token
// no longer identifies the live claim (another worker took over, or the
// sweeper reclaimed it). The caller must abort without writing.
var ErrClaimTokenMismatch = errors.New("knowledge_compile: claim token mismatch")

// notifySubject is the NATS wake-up channel: publishers push a
// {dataset_id} payload here after appending to a KB's backlog; workers
// subscribe to wake promptly. It carries no routing payload — MySQL is the
// scheduling truth.
const notifySubject = "notify.kc.workers"

// Dataset compile lifecycle states. Defined in entity so the scheduler, the
// dataset service (status API) and tests share one source of truth.
const (
	DatasetStateIdle      = entity.DatasetStateIdle
	DatasetStatePending   = entity.DatasetStatePending
	DatasetStateRunning   = entity.DatasetStateRunning
	DatasetStateCompleted = entity.DatasetStateCompleted
	DatasetStateFailed    = entity.DatasetStateFailed
)

// BacklogEntry is one scheduling unit appended to a KB's backlog.
// It carries the doc id plus the original event kind so the consumer
// can re-apply the same tombstone handling as the broker-based design without
// re-reading the queue. The backlog is an ordered log; the last event for a
// given doc (by queue position) wins.
//
// Variants records the compile types (tree/structure/wiki/mindmap) produced by
// the doc-level compile for this doc, so the consumer can group a claimed batch
// into per-variant sub-batches and dispatch each to its own dataset-level
// compile path. TaskTypes preserves the original frontend-facing category for
// each template, so structure sub-kinds such as Graph, Timeline, and PageIndex
// can be logged separately. Both fields are empty (nil) for events published
// before they existed; the consumer falls back to the legacy unified path when
// the fields are absent.
type BacklogEntry struct {
	DocID     string   `json:"doc_id"`
	EventType string   `json:"event_type"`
	Variants  []string `json:"variants,omitempty"`
	TaskTypes []string `json:"task_types,omitempty"`
}

// ClaimResult is returned by Scheduler.Claim: the KB's tenant plus the closed
// batch of entries moved into inflight, and the token identifying this claim.
type ClaimResult struct {
	DatasetID string
	TenantID  string
	Entries   []BacklogEntry
	Token     string
}

// Publisher is the producer-side role. It appends a document
// event to the dataset's durable backlog and wakes idle workers. MySQL is the
// system of record; NATS notify is only a best-effort wake-up. Publish is the
// single producer entry point so a publisher never forgets to Notify after
// enqueue (the two are now one atomic call site).
type Publisher interface {
	// Provision ensures the backing store (table + notify subject) exists.

	// Publish records one doc event in the dataset's durable backlog and wakes
	// idle workers. It is transactional so concurrent publishers do not clobber
	// each other's backlog, and it always pairs the append with a notify.
	// variants carries the doc-level compile types (tree/structure/wiki/mindmap)
	// for completed events; taskTypes carries the frontend-facing categories for
	// those templates, including the products removed by deleted events.
	Publish(ctx context.Context, tenantID, datasetID, docID, eventType string, variants, taskTypes []string) error
}

// Claimer is the consumer-side role. A cluster of competing
// workers claims closed batches (backlog -> inflight, a move not a copy) per
// dataset, keeps the lease alive while processing, and acks when done. The claim
// is per-KB, so the same dataset is serialized by its single live lease.
type Claimer interface {
	// TryClaim finds a dataset with ready backlog and no live lease, or reclaims
	// an expired lease, claims it atomically, and returns the closed batch.
	// ok is false when there is nothing to claim or reclaim.
	TryClaim(ctx context.Context) (ClaimResult, bool, error)
	// Claim claims datasetID directly (no batch-size argument; the implementation
	// decides the batch boundary). acquired=false when a live lease already holds
	// the row (the race was lost) or the backlog is empty.
	Claim(ctx context.Context, datasetID string) (ClaimResult, bool, error)
	// TouchClaim extends the lease while processing (heartbeat). Returns false
	// when the lease is gone (taken over / reclaimed) so the worker must abort.
	TouchClaim(ctx context.Context, datasetID, token string, ttl time.Duration) (bool, error)
	// Ack removes the claimed batch from inflight; clears the claim metadata
	// only when backlog is also empty.
	Ack(ctx context.Context, datasetID, token string, batch []BacklogEntry) (backlogRemaining int, err error)

	// SetError records a diagnostic message for a failed batch without changing
	// the lifecycle state (the batch is left for retry, so state stays running).
	// It is best-effort for observability. token must be the claim token of the
	// batch that failed: the update only applies while that exact claim is still
	// live, so a stale worker whose lease was reclaimed cannot overwrite the
	// status of the worker that took over.
	SetError(ctx context.Context, datasetID, token, errMsg string) error
	// FailClaim records a failed batch attempt, requeues the claimed inflight
	// entries into backlog, and applies exponential retry backoff. When the
	// durable attempt count reaches maxAttempts the dataset is marked failed and
	// automatic retries stop. It returns the attempt number and whether the
	// failure is terminal.
	FailClaim(ctx context.Context, datasetID, token, errMsg string, maxAttempts int, retryBackoff time.Duration) (attempt int, terminal bool, err error)
	// UpdateProgress records the current batch phase and progress while the
	// claim is live. Updates from a stale worker are ignored by token.
	UpdateProgress(ctx context.Context, datasetID, token string, progress float64, phase, message string) error

	// CancelInflight drops a dataset's claim back into the backlog so a rewrite
	// can start from a clean index. The caller holds WithDatasetLock across
	// cancellation and the rewrite so another worker cannot claim the requeued
	// batch before the rewrite finishes. Workers verify their claim token inside
	// that fence before every destructive write. An expired claim is also cleared
	// because its worker may still be running.
	CancelInflight(ctx context.Context, datasetID, token string) error

	// WithDatasetLock executes fn while holding an exclusive per-dataset write
	// fence that serializes writer side effects and dataset rebuilds. The MySQL
	// implementation holds a row in a dedicated write-lock table, not the
	// scheduler row, so publishers and lease heartbeats can proceed during engine
	// I/O. SQLite uses a process-local keyed lock and does not hold a database write
	// transaction during engine I/O. claimToken is read after acquiring the fence.
	WithDatasetLock(ctx context.Context, datasetID string, fn func(claimToken string) error) error

	// SubscribeNotify returns a channel of dataset ids pushed by Publish, or nil
	// when the implementation has no push wake-up (callers fall back to polling).
	SubscribeNotify(ctx context.Context) (<-chan string, error)
}

// newScheduler is the production constructor: a MySQL-backed scheduler with an
// optional NATS wake-up. holder identifies this ingestor instance; ttl is the
// claim lease duration. The returned *mysqlScheduler satisfies both Publisher
// and Claimer.
func newScheduler(db *gorm.DB, mq engine.MessageQueue, holder string, ttl time.Duration) *mysqlScheduler {
	if ttl <= 0 {
		ttl = 2 * time.Minute
	}
	return &mysqlScheduler{db: db, mq: mq, holder: holder, leaseTTL: ttl, claimBatchSize: defaultClaimBatch}
}

// ---- MySQL-backed scheduler ----

type mysqlScheduler struct {
	db             *gorm.DB
	mq             engine.MessageQueue
	holder         string
	leaseTTL       time.Duration
	claimBatchSize int
}

type datasetWriteLock struct {
	token chan struct{}
	refs  int
}

const sqliteDatasetWriteLockKey = "sqlite-dataset-write-fence"

var datasetWriteLocks = struct {
	sync.Mutex
	locks map[string]*datasetWriteLock
}{locks: make(map[string]*datasetWriteLock)}

func acquireDatasetWriteLock(ctx context.Context, datasetID string) (func(), error) {
	datasetWriteLocks.Lock()
	lock := datasetWriteLocks.locks[datasetID]
	if lock == nil {
		lock = &datasetWriteLock{token: make(chan struct{}, 1)}
		lock.token <- struct{}{}
		datasetWriteLocks.locks[datasetID] = lock
	}
	lock.refs++
	datasetWriteLocks.Unlock()

	select {
	case <-ctx.Done():
		releaseDatasetWriteLockRef(datasetID, lock)
		return nil, ctx.Err()
	case <-lock.token:
		return func() {
			lock.token <- struct{}{}
			releaseDatasetWriteLockRef(datasetID, lock)
		}, nil
	}
}

func releaseDatasetWriteLockRef(datasetID string, lock *datasetWriteLock) {
	datasetWriteLocks.Lock()
	defer datasetWriteLocks.Unlock()
	lock.refs--
	if lock.refs == 0 {
		delete(datasetWriteLocks.locks, datasetID)
	}
}

func (s *mysqlScheduler) withSQLiteWriteLock(ctx context.Context, fn func() error) error {
	if s.db == nil || s.db.Dialector.Name() != "sqlite" {
		return fn()
	}
	unlock, err := acquireDatasetWriteLock(ctx, sqliteDatasetWriteLockKey)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

// defaultClaimBatch is the closed-batch boundary when Claim is invoked without
// an explicit size (the previous batchSize argument).
const defaultClaimBatch = 32

// appendQueueEntries requires the caller to hold the dataset scheduling row
// lock. Positions preserve append order without deduplicating document events.
func appendQueueEntries(tx *gorm.DB, table, datasetID string, entries []entity.KnowledgeCompileEntry) error {
	if len(entries) == 0 {
		return nil
	}
	var lastPosition int64
	if err := tx.Table(table).Where("dataset_id = ?", datasetID).
		Select("COALESCE(MAX(queue_position), 0)").Scan(&lastPosition).Error; err != nil {
		return err
	}
	for i := range entries {
		entries[i].DatasetID = datasetID
		entries[i].QueuePosition = lastPosition + int64(i) + 1
	}
	return tx.Table(table).CreateInBatches(&entries, defaultClaimBatch).Error
}

// requeueInflight appends the inflight queue after the existing backlog, as
// cancellation and lease recovery do. The caller holds the dataset row lock.
func requeueInflight(tx *gorm.DB, datasetID string) (int64, error) {
	backlogTable := (entity.KnowledgeCompileBacklog{}).TableName()
	inflightTable := (entity.KnowledgeCompileInflight{}).TableName()
	var lastPosition int64
	if err := tx.Table(backlogTable).Where("dataset_id = ?", datasetID).
		Select("COALESCE(MAX(queue_position), 0)").Scan(&lastPosition).Error; err != nil {
		return 0, err
	}
	// Both table names are fixed entity names. Copying within SQL also bounds
	// memory when recovering an unusually large inflight queue.
	res := tx.Exec("INSERT INTO "+backlogTable+
		" (dataset_id, doc_id, queue_position, event_type, variants, task_types) "+
		"SELECT dataset_id, doc_id, queue_position + ?, event_type, variants, task_types FROM "+inflightTable+
		" WHERE dataset_id = ?", lastPosition, datasetID)
	if res.Error != nil {
		return 0, res.Error
	}
	if err := tx.Where("dataset_id = ?", datasetID).Delete(&entity.KnowledgeCompileInflight{}).Error; err != nil {
		return 0, err
	}
	return res.RowsAffected, nil
}

// Publish appends one doc event to the dataset's durable backlog and wakes idle
// workers. The append is transactional (concurrent publishers do not clobber
// each other's backlog), and the notify is always paired with the append so a
// producer never needs a separate Notify call.
func (s *mysqlScheduler) Publish(ctx context.Context, tenantID, datasetID, docID, eventType string, variants, taskTypes []string) error {
	return s.publishEntry(ctx, tenantID, datasetID, BacklogEntry{DocID: docID, EventType: eventType, Variants: variants, TaskTypes: taskTypes})
}

// loadRow fetches the dataset scheduling row (no lock). Returns nil (no error)
// when the row does not exist yet.
func (s *mysqlScheduler) loadRow(ctx context.Context, datasetID string) (*entity.KnowledgeCompileDataset, error) {
	var row entity.KnowledgeCompileDataset
	if err := s.db.WithContext(ctx).Where("dataset_id = ?", datasetID).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (s *mysqlScheduler) publish(ctx context.Context, tenantID, datasetID, docID, eventType string, variants, taskTypes []string) error {
	return s.publishEntry(ctx, tenantID, datasetID, BacklogEntry{DocID: docID, EventType: eventType, Variants: variants, TaskTypes: taskTypes})
}

func (s *mysqlScheduler) publishEntry(ctx context.Context, tenantID, datasetID string, entry BacklogEntry) error {
	if s.db == nil {
		return nil
	}
	// KnowledgeCompileDataset.dataset_id is the PRIMARY KEY, so the SELECT ... FOR
	// UPDATE below also takes an InnoDB gap lock for a not-yet-existing dataset;
	// concurrent publishers for the same dataset serialize on that lock and the
	// loser observes the row already present. FirstOrCreate then reliably finds
	// or inserts exactly one row, and the append below runs under the same row
	// lock so concurrent appends from different publishers cannot interleave.
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Set the key/tenant fields on the struct itself (not only via a string
		// Where) so the inserted row is fully populated and later queries by
		// dataset_id find it (M19: a raw-string Where alone leaves DatasetID
		// blank on the created row).
		row := entity.KnowledgeCompileDataset{
			DatasetID: datasetID,
			TenantID:  tenantID,
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("dataset_id = ?", datasetID).
			FirstOrCreate(&row).Error; err != nil {
			return err
		}
		if row.TenantID == "" {
			row.TenantID = tenantID
		}
		if row.State == DatasetStateFailed {
			row.RetryCount = 0
			row.ErrorMsg = ""
		}
		if err := appendQueueEntries(tx, (entity.KnowledgeCompileBacklog{}).TableName(), datasetID,
			[]entity.KnowledgeCompileEntry{{DocID: entry.DocID, EventType: entry.EventType, Variants: entry.Variants, TaskTypes: entry.TaskTypes}}); err != nil {
			return err
		}
		// Surface a pending state unless a worker is already running (a live lease
		// means the consumer is mid-merge on this KB; a pending transition would
		// wrongly hide that). completed -> pending when new work arrives.
		if row.State != DatasetStateRunning {
			row.State = DatasetStatePending
		}
		return tx.Save(&row).Error
	})
	if err != nil {
		return fmt.Errorf("knowledge_compile: publish backlog %s: %w", datasetID, err)
	}
	common.Info("knowledge_compile: published backlog entry",
		zap.String("dataset_id", datasetID),
		zap.String("tenant_id", tenantID),
		zap.String("doc_id", entry.DocID),
		zap.String("event_type", entry.EventType))
	return s.notify(ctx, datasetID)
}

// lockWriteFence creates and locks the dedicated per-dataset write-fence row.
// Operations that also change claim ownership acquire this before the scheduler
// row. Queue publishers and lease heartbeats do not acquire it.
func lockWriteFence(tx *gorm.DB, datasetID string) error {
	row := entity.KnowledgeCompileWriteLock{DatasetID: datasetID}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return fmt.Errorf("knowledge_compile: create write fence %s: %w", datasetID, err)
	}
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("dataset_id = ?", datasetID).Take(&row).Error; err != nil {
		return fmt.Errorf("knowledge_compile: lock write fence %s: %w", datasetID, err)
	}
	return nil
}

func loadSchedulerRow(tx *gorm.DB, datasetID string, lock bool) (entity.KnowledgeCompileDataset, bool, error) {
	query := tx.Where("dataset_id = ?", datasetID)
	if lock {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	var row entity.KnowledgeCompileDataset
	result := query.Limit(1).Find(&row)
	return row, result.RowsAffected > 0, result.Error
}

func lockSchedulerRow(tx *gorm.DB, datasetID string) (entity.KnowledgeCompileDataset, bool, error) {
	if err := lockWriteFence(tx, datasetID); err != nil {
		return entity.KnowledgeCompileDataset{}, false, err
	}
	return loadSchedulerRow(tx, datasetID, true)
}

// WithDatasetLock holds the write-fence row for the duration of fn. Scheduler
// state remains independently writable, so queue publishers and lease
// heartbeats are not blocked by engine I/O.
func (s *mysqlScheduler) WithDatasetLock(ctx context.Context, datasetID string, fn func(claimToken string) error) error {
	if s.db == nil {
		// No DB (test/no-op scheduler): nothing to serialize against.
		return fn("")
	}
	if s.db.Dialector.Name() == "sqlite" {
		unlock, err := acquireDatasetWriteLock(ctx, sqliteDatasetWriteLockKey)
		if err != nil {
			return err
		}
		defer unlock()
		var row entity.KnowledgeCompileDataset
		err = s.db.WithContext(ctx).Select("claim_token").Where("dataset_id = ?", datasetID).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fn("")
		}
		if err != nil {
			return err
		}
		return fn(row.ClaimToken)
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := lockWriteFence(tx, datasetID); err != nil {
			return err
		}
		row, found, err := loadSchedulerRow(tx.Select("claim_token"), datasetID, false)
		if err != nil {
			return err
		}
		if !found {
			return fn("")
		}
		return fn(row.ClaimToken)
	})
}

// claimRow atomically claims the closed batch from the row identified by
// datasetID: it takes a FOR UPDATE row lock, refuses a live lease, moves up to
// claimBatchSize entries from backlog to inflight, and stamps the lease. The
// callers (Claim and TryClaim) differ only in how they pick the datasetID; the
// claim itself is identical so both share this helper and stay race-free.
func (s *mysqlScheduler) claimRow(ctx context.Context, tx *gorm.DB, datasetID string) (ClaimResult, bool, error) {
	row, found, err := lockSchedulerRow(tx, datasetID)
	if err != nil {
		return ClaimResult{}, false, err
	}
	if !found {
		return ClaimResult{}, false, nil // nothing to claim
	}
	now := time.Now()
	if row.State == DatasetStateFailed {
		return ClaimResult{}, false, nil // retry budget exhausted; wait for new work
	}
	if row.ClaimExpiresAt != nil && row.ClaimExpiresAt.After(now) {
		return ClaimResult{}, false, nil // live lease or retry backoff window
	}
	var backlog []entity.KnowledgeCompileEntry
	if err := tx.Table((entity.KnowledgeCompileBacklog{}).TableName()).
		Where("dataset_id = ?", datasetID).Order("queue_position ASC").
		Limit(s.claimBatchSize).Find(&backlog).Error; err != nil {
		return ClaimResult{}, false, err
	}
	if len(backlog) == 0 {
		return ClaimResult{}, false, nil
	}
	positions := make([]int64, len(backlog))
	batch := make([]BacklogEntry, len(backlog))
	for i, entry := range backlog {
		positions[i] = entry.QueuePosition
		batch[i] = BacklogEntry{DocID: entry.DocID, EventType: entry.EventType, Variants: entry.Variants, TaskTypes: entry.TaskTypes}
	}
	if err := appendQueueEntries(tx, (entity.KnowledgeCompileInflight{}).TableName(), datasetID, backlog); err != nil {
		return ClaimResult{}, false, err
	}
	if err := tx.Where("dataset_id = ? AND queue_position IN ?", datasetID, positions).
		Delete(&entity.KnowledgeCompileBacklog{}).Error; err != nil {
		return ClaimResult{}, false, err
	}
	var remaining int64
	if err := tx.Model(&entity.KnowledgeCompileBacklog{}).Where("dataset_id = ?", datasetID).Count(&remaining).Error; err != nil {
		return ClaimResult{}, false, err
	}
	row.ClaimOwner = s.holder
	row.ClaimToken = generateHolder()
	exp := now.Add(s.leaseTTL)
	row.ClaimExpiresAt = &exp
	row.State = DatasetStateRunning
	row.ErrorMsg = ""
	row.Progress = 0
	row.CurrentPhase = "claiming"
	row.ProgressMsg = ""
	if err := tx.Save(&row).Error; err != nil {
		return ClaimResult{}, false, err
	}
	common.Info("knowledge_compile: claimed dataset batch",
		zap.String("dataset_id", row.DatasetID),
		zap.String("tenant_id", row.TenantID),
		zap.Int("batch_size", len(batch)),
		zap.Int64("backlog_remaining", remaining),
		zap.String("token", row.ClaimToken),
		zap.Any("batch", batch))
	return ClaimResult{DatasetID: row.DatasetID, TenantID: row.TenantID, Entries: batch, Token: row.ClaimToken}, true, nil
}

func (s *mysqlScheduler) Claim(ctx context.Context, datasetID string) (ClaimResult, bool, error) {
	if s.db == nil {
		return ClaimResult{}, false, nil
	}
	var res ClaimResult
	var acquired bool
	err := s.withSQLiteWriteLock(ctx, func() error {
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			cr, ok, e := s.claimRow(ctx, tx, datasetID)
			if e != nil {
				return e
			}
			res, acquired = cr, ok
			return nil
		})
	})
	if err != nil {
		return ClaimResult{}, false, err
	}
	return res, acquired, nil
}

func (s *mysqlScheduler) Ack(ctx context.Context, datasetID, token string, batch []BacklogEntry) (int, error) {
	if s.db == nil {
		return 0, nil
	}
	var remaining int
	err := s.withSQLiteWriteLock(ctx, func() error {
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			row, found, err := lockSchedulerRow(tx, datasetID)
			if err != nil {
				return err
			}
			if !found {
				return ErrClaimTokenMismatch
			}
			if row.ClaimToken != token {
				return ErrClaimTokenMismatch
			}
			if len(batch) > 0 {
				pairs := make([][]interface{}, len(batch))
				for i, entry := range batch {
					pairs[i] = []interface{}{entry.DocID, entry.EventType}
				}
				if err := tx.Where("dataset_id = ? AND (doc_id, event_type) IN ?", datasetID, pairs).
					Delete(&entity.KnowledgeCompileInflight{}).Error; err != nil {
					return err
				}
			}
			var inflight int64
			if err := tx.Model(&entity.KnowledgeCompileInflight{}).Where("dataset_id = ?", datasetID).Count(&inflight).Error; err != nil {
				return err
			}
			if inflight == 0 {
				row.ClaimOwner = ""
				row.ClaimToken = ""
				row.ClaimExpiresAt = nil
			}
			row.RetryCount = 0
			var backlog int64
			if err := tx.Model(&entity.KnowledgeCompileBacklog{}).Where("dataset_id = ?", datasetID).Count(&backlog).Error; err != nil {
				return err
			}
			remaining = int(backlog)
			// Backlog still has work -> pending; drained to empty -> completed.
			if remaining > 0 {
				row.State = DatasetStatePending
			} else {
				row.State = DatasetStateCompleted
				now := time.Now()
				row.LastCompletedAt = &now
			}
			if err := tx.Save(&row).Error; err != nil {
				return err
			}
			return nil
		})
	})
	if err != nil {
		return 0, err
	}
	common.Info("knowledge_compile: acked dataset batch",
		zap.String("dataset_id", datasetID),
		zap.Int("batch_size", len(batch)),
		zap.Int("backlog_remaining", remaining),
		zap.Any("batch", batch))
	return remaining, nil
}

// SetError records a best-effort diagnostic on the dataset row when a batch
// merge fails (consumer failure path). It does not change the lifecycle state:
// a failed batch is left in backlog for retry, so the row stays running/pending
// and the error message is surfaced by the status API for diagnosis.
//
// token scopes the write to the exact claim that failed: the update only lands
// while that claim token is still live on the row. If the original worker's
// lease expired and another worker took over (a new claim token), a stale
// SetError from the old worker is a no-op and cannot overwrite the new worker's
// status/diagnostic.
func (s *mysqlScheduler) SetError(ctx context.Context, datasetID, token, errMsg string) error {
	if s.db == nil {
		return nil
	}
	msg := errMsg
	if len(msg) > 4000 {
		// Drop the character the cut splits, so error_msg stays valid UTF-8.
		msg = strings.ToValidUTF8(msg[:4000], "")
	}
	res := s.db.WithContext(ctx).Model(&entity.KnowledgeCompileDataset{}).
		Where("dataset_id = ? AND claim_token = ?", datasetID, token).
		Update("error_msg", msg)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		common.Warn("knowledge_compile: set_error ignored (claim token mismatch / lease reclaimed)",
			zap.String("dataset_id", datasetID))
	}
	return nil
}

// FailClaim releases a failed claim back into the backlog, increments the
// durable retry counter and applies exponential backoff. When maxAttempts is
// reached the dataset is marked failed and no longer claimed automatically.
func (s *mysqlScheduler) FailClaim(ctx context.Context, datasetID, token, errMsg string, maxAttempts int, retryBackoff time.Duration) (int, bool, error) {
	if s.db == nil {
		return 0, false, nil
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if retryBackoff < 0 {
		retryBackoff = 0
	}
	var attempt int
	var terminal bool
	err := s.withSQLiteWriteLock(ctx, func() error {
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			row, found, err := lockSchedulerRow(tx, datasetID)
			if err != nil {
				return err
			}
			if !found {
				return ErrClaimTokenMismatch
			}
			if row.ClaimToken != token {
				return ErrClaimTokenMismatch
			}
			if _, err := requeueInflight(tx, datasetID); err != nil {
				return err
			}
			row.RetryCount++
			attempt = row.RetryCount
			terminal = attempt >= maxAttempts
			row.ClaimOwner = ""
			row.ClaimToken = ""
			if len(errMsg) > 4000 {
				errMsg = errMsg[:4000]
			}
			row.ErrorMsg = errMsg
			if terminal {
				row.State = DatasetStateFailed
				row.ClaimExpiresAt = nil
				row.CurrentPhase = "failed"
			} else {
				row.State = DatasetStatePending
				backoff := retryBackoff
				for i := 1; i < attempt && backoff > 0; i++ {
					backoff *= 2
					if backoff > 10*time.Minute {
						backoff = 10 * time.Minute
						break
					}
				}
				expires := time.Now().Add(backoff)
				row.ClaimExpiresAt = &expires
				row.CurrentPhase = "retry_wait"
			}
			return tx.Save(&row).Error
		})
	})
	if err != nil {
		return 0, false, err
	}
	return attempt, terminal, nil
}

const progressMessageMaxLength = 3000

func appendProgressMessage(previous, message string) string {
	if message == "" {
		return previous
	}
	if previous == "" {
		if len([]rune(message)) > progressMessageMaxLength {
			return string([]rune(message)[len([]rune(message))-progressMessageMaxLength:])
		}
		return message
	}
	joined := previous + "\n" + message
	if len([]rune(joined)) > progressMessageMaxLength {
		runes := []rune(joined)
		return string(runes[len(runes)-progressMessageMaxLength:])
	}
	return joined
}

// UpdateProgress records a best-effort phase update for the active claim. The
// token check prevents a worker whose lease was reclaimed from overwriting the
// progress of the new owner.
func (s *mysqlScheduler) UpdateProgress(ctx context.Context, datasetID, token string, progress float64, phase, message string) error {
	if s.db == nil {
		return nil
	}
	if progress < 0 {
		progress = 0
	}
	if progress > 1 {
		progress = 1
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row entity.KnowledgeCompileDataset
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("dataset_id = ?", datasetID).First(&row).Error; err != nil {
			return err
		}
		if row.ClaimToken != token {
			return nil
		}
		row.Progress = progress
		row.CurrentPhase = phase
		row.ProgressMsg = appendProgressMessage(row.ProgressMsg, message)
		return tx.Save(&row).Error
	})
}

// CancelInflight drops a dataset's claim back into the backlog so a rewrite can
// start from a clean index. The caller must hold WithDatasetLock across
// cancellation and the rewrite. A claim is cleared even after expiry because
// its worker may still be running. The dropped batch is re-marked pending and
// is reprocessed after the rebuild republishes the dataset documents.
func (s *mysqlScheduler) CancelInflight(ctx context.Context, datasetID, token string) error {
	if s.db == nil {
		return nil
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var row entity.KnowledgeCompileDataset
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("dataset_id = ?", datasetID).First(&row).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		// A token identifies a claim even after its lease lapsed: the worker
		// may still be running and could pass the write-fence token check. Clear
		// it whenever one is set, not only while the lease is live, so a stale
		// worker cannot repopulate the store after the rebuild clears it.
		if row.ClaimToken == "" {
			return nil
		}
		if _, err := requeueInflight(tx, datasetID); err != nil {
			return err
		}
		row.ClaimOwner = ""
		row.ClaimToken = ""
		row.ClaimExpiresAt = nil
		row.State = DatasetStatePending
		return tx.Save(&row).Error
	})
	if err != nil {
		return fmt.Errorf("knowledge_compile: cancel inflight %s: %w", datasetID, err)
	}
	return nil
}

func (s *mysqlScheduler) TouchClaim(ctx context.Context, datasetID, token string, ttl time.Duration) (bool, error) {
	if s.db == nil {
		return false, nil
	}
	res := s.db.WithContext(ctx).Model(&entity.KnowledgeCompileDataset{}).
		Where("dataset_id = ? AND claim_token = ?", datasetID, token).
		Update("claim_expires_at", time.Now().Add(ttl))
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected == 0 {
		common.Warn("knowledge_compile: claim touch failed (lease lost or token mismatch)",
			zap.String("dataset_id", datasetID), zap.String("token", token))
	}
	return res.RowsAffected > 0, nil
}

// TryClaim finds a dataset with ready backlog and no live lease, or reclaims an
// expired lease, claims it atomically within a single transaction, and returns
// the closed batch. ok is false when there is nothing to claim or reclaim.
//
// The find and the claim run inside one locked transaction so there is no race
// window between picking a dataset and taking its lease: a concurrent worker
// cannot claim the same row out from under us. Reclaim is inlined here so the
// sweeper and the poller share one entry point (no separate ReclaimExpired).
func (s *mysqlScheduler) TryClaim(ctx context.Context) (ClaimResult, bool, error) {
	if s.db == nil {
		return ClaimResult{}, false, nil
	}
	var res ClaimResult
	var acquired bool
	// Candidate reads precede the dataset lock. Read committed ensures the
	// queue reads after that lock see events committed while it was acquired.
	err := s.withSQLiteWriteLock(ctx, func() error {
		return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			now := time.Now()
			// 1) a ready dataset (backlog, no live lease) — claim it directly.
			if id, ok, err := s.findClaimableID(ctx, tx, now); err != nil {
				return err
			} else if ok {
				cr, ok, e := s.claimRow(ctx, tx, id)
				if e != nil {
					return e
				}
				res, acquired = cr, ok
				return nil
			}
			// 2) reclaim an expired lease back into backlog, then claim it.
			if id, ok, e := s.reclaimOne(ctx, tx, now); e != nil {
				return e
			} else if ok {
				cr, ok, e := s.claimRow(ctx, tx, id)
				if e != nil {
					return e
				}
				res, acquired = cr, ok
				return nil
			}
			return nil
		}, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	})
	if err != nil {
		return ClaimResult{}, false, err
	}
	return res, acquired, nil
}

// findClaimableID returns one dataset id with non-empty backlog and no live
// lease, or ok=false when none exists. claimRow locks and rechecks the selected
// dataset before moving any queue entries.
func (s *mysqlScheduler) findClaimableID(ctx context.Context, tx *gorm.DB, now time.Time) (string, bool, error) {
	var id string
	backlog := tx.Model(&entity.KnowledgeCompileBacklog{}).Select("1").
		Where("dataset_id = knowledge_compile_docs.dataset_id")
	err := tx.Model(&entity.KnowledgeCompileDataset{}).
		Where("(claim_expires_at IS NULL OR claim_expires_at <= ?) AND state <> ? AND EXISTS (?)", now, DatasetStateFailed, backlog).
		Order("priority DESC, updated_at ASC").
		Limit(1).
		Pluck("dataset_id", &id).Error
	return id, id != "", err
}

// reclaimOne moves one expired inflight batch back to backlog (crash recovery)
// and returns that dataset id, or ok=false when nothing is expired. It runs
// inside caller's transaction so the reclaimed row remains locked when the
// caller claims it.
func (s *mysqlScheduler) reclaimOne(ctx context.Context, tx *gorm.DB, now time.Time) (string, bool, error) {
	inflight := tx.Model(&entity.KnowledgeCompileInflight{}).Select("1").
		Where("dataset_id = knowledge_compile_docs.dataset_id")
	var candidate entity.KnowledgeCompileDataset
	if err := tx.Model(&entity.KnowledgeCompileDataset{}).
		Where("claim_expires_at IS NOT NULL AND claim_expires_at <= ? AND EXISTS (?)", now, inflight).
		Order("priority DESC, updated_at ASC").Limit(1).Take(&candidate).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	cur, found, err := lockSchedulerRow(tx, candidate.DatasetID)
	if err != nil {
		return "", false, err
	}
	if !found {
		return "", false, nil
	}
	if cur.ClaimExpiresAt != nil && cur.ClaimExpiresAt.After(now) {
		return "", false, nil
	}
	reclaimed, err := requeueInflight(tx, cur.DatasetID)
	if err != nil {
		return "", false, err
	}
	if reclaimed == 0 {
		return "", false, nil
	}
	cur.ClaimOwner = ""
	cur.ClaimToken = ""
	cur.ClaimExpiresAt = nil
	cur.State = DatasetStatePending
	if err := tx.Save(&cur).Error; err != nil {
		return "", false, err
	}
	common.Warn("knowledge_compile: reclaimed expired inflight lease",
		zap.String("dataset_id", cur.DatasetID),
		zap.String("tenant_id", cur.TenantID),
		zap.Int64("reclaimed_entries", reclaimed))
	return cur.DatasetID, true, nil
}

// notify is the best-effort wake-up published after a successful Publish. It is
// a no-op without a configured NATS subject; callers fall back to polling.
func (s *mysqlScheduler) notify(ctx context.Context, datasetID string) error {
	if s.mq == nil {
		return nil
	}
	payload, _ := json.Marshal(map[string]string{"dataset_id": datasetID})
	if err := s.mq.PublishKnowledgeCompile(notifySubject, payload); err != nil {
		common.Warn("knowledge_compile: publish notify failed (workers will poll)",
			zap.String("dataset_id", datasetID), zap.Error(err))
		return err
	}
	common.Info("knowledge_compile: published worker notify", zap.String("dataset_id", datasetID))
	return nil
}

func (s *mysqlScheduler) SubscribeNotify(ctx context.Context) (<-chan string, error) {
	if s.mq == nil {
		return nil, nil
	}
	return s.mq.SubscribeNotify(ctx)
}

// removeEntries drops every entry in batch from the inflight slice (match by
// doc_id + event_type). The batch is the exact set the worker claimed, so
// this is a precise removal, not a "clear all" — any inflight added by a
// concurrent claim is preserved.
//
// The key is doc_id+"\x00"+event_type: BacklogEntry now carries a Variants
// slice which is not comparable, so it cannot be used as a Go map key. Variants
// deliberately does not participate in the removal match — Ack still removes by
// doc_id + event_type so an entry whose Variants differ from the inflight copy
// is still removed exactly once.
func removeEntries(inflight, batch []BacklogEntry) []BacklogEntry {
	if len(batch) == 0 {
		return inflight
	}
	drop := make(map[string]bool, len(batch))
	for _, e := range batch {
		drop[e.DocID+"\x00"+e.EventType] = true
	}
	out := make([]BacklogEntry, 0, len(inflight))
	for _, e := range inflight {
		if drop[e.DocID+"\x00"+e.EventType] {
			continue
		}
		out = append(out, e)
	}
	return out
}

// ---- in-memory scheduler for tests ----

type fakeRow struct {
	tenant       string
	backlog      []BacklogEntry
	inflight     []BacklogEntry
	owner        string
	token        string
	expires      *time.Time
	state        string
	errorMsg     string
	progress     float64
	currentPhase string
	progressMsg  string
	retryCount   int
	// writeMu serializes per-dataset writer side effects and rebuilds.
	writeMu sync.Mutex
}

// FakeScheduler is an in-memory Publisher + Claimer used by tests. It mirrors
// the MySQL semantics (move-not-copy claim, token-checked ack, lease takeover).
type FakeScheduler struct {
	mu       sync.Mutex
	rows     map[string]*fakeRow
	notifyCh chan string
	holder   string
	leaseTTL time.Duration
}

// NewFakeScheduler constructs an in-memory scheduler for tests.
func NewFakeScheduler() *FakeScheduler {
	return &FakeScheduler{
		rows:     map[string]*fakeRow{},
		notifyCh: make(chan string, 64),
		holder:   generateHolder(),
		leaseTTL: 2 * time.Minute,
	}
}

// Publish appends one doc event and pushes a notify (same contract as MySQL).
func (f *FakeScheduler) Publish(_ context.Context, tenantID, datasetID, docID, eventType string, variants, taskTypes []string) error {
	return f.publishEntry(tenantID, datasetID, BacklogEntry{DocID: docID, EventType: eventType, Variants: variants, TaskTypes: taskTypes})
}

// PublishedCount returns the total number of backlog events published across
// all datasets. Tests use it to assert that a code path did not trigger a
// dataset-level knowledge-compile rebuild (PublishCompleted).
func (f *FakeScheduler) PublishedCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, r := range f.rows {
		n += len(r.backlog)
	}
	return n
}

func (f *FakeScheduler) publishEntry(tenantID, datasetID string, entry BacklogEntry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[datasetID]
	if !ok {
		r = &fakeRow{tenant: tenantID}
		f.rows[datasetID] = r
	}
	if r.tenant == "" {
		r.tenant = tenantID
	}
	r.backlog = append(r.backlog, entry)
	if r.state == DatasetStateFailed {
		r.retryCount = 0
		r.errorMsg = ""
	}
	// Mirror the MySQL scheduler: surface pending unless a worker is running.
	if r.state != DatasetStateRunning {
		r.state = DatasetStatePending
	}
	select {
	case f.notifyCh <- datasetID:
	default:
	}
	return nil
}

func (f *FakeScheduler) Claim(_ context.Context, datasetID string) (ClaimResult, bool, error) {
	return f.claimDataset(datasetID, false)
}

func (f *FakeScheduler) claimDataset(datasetID string, reclaimExpired bool) (ClaimResult, bool, error) {
	f.mu.Lock()
	r, ok := f.rows[datasetID]
	f.mu.Unlock()
	if !ok {
		return ClaimResult{}, false, nil
	}
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	if r.state == DatasetStateFailed {
		return ClaimResult{}, false, nil
	}
	if r.expires != nil && r.expires.After(now) {
		return ClaimResult{}, false, nil
	}
	if reclaimExpired && len(r.inflight) > 0 {
		r.backlog = append(r.backlog, r.inflight...)
		r.inflight = nil
		r.owner, r.token, r.expires = "", "", nil
		r.state = DatasetStatePending
	}
	if len(r.backlog) == 0 {
		return ClaimResult{}, false, nil
	}
	n := min(defaultClaimBatch, len(r.backlog))
	batch := append([]BacklogEntry{}, r.backlog[:n]...)
	r.inflight = append(r.inflight, batch...)
	r.backlog = append([]BacklogEntry{}, r.backlog[n:]...)
	r.owner = f.holder
	r.token = generateHolder()
	exp := now.Add(f.leaseTTL)
	r.expires = &exp
	r.state = DatasetStateRunning
	r.errorMsg = ""
	r.progress = 0
	r.currentPhase = "claiming"
	r.progressMsg = ""
	return ClaimResult{DatasetID: datasetID, TenantID: r.tenant, Entries: batch, Token: r.token}, true, nil
}

func (f *FakeScheduler) Ack(_ context.Context, datasetID, token string, batch []BacklogEntry) (int, error) {
	f.mu.Lock()
	r, ok := f.rows[datasetID]
	f.mu.Unlock()
	if !ok {
		return 0, ErrClaimTokenMismatch
	}
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.token != token {
		return 0, ErrClaimTokenMismatch
	}
	r.inflight = removeEntries(r.inflight, batch)
	if len(r.inflight) == 0 {
		r.owner, r.token, r.expires = "", "", nil
	}
	r.retryCount = 0
	// Mirror the MySQL scheduler: backlog still has work -> pending; drained -> completed.
	if len(r.backlog) > 0 {
		r.state = DatasetStatePending
	} else {
		r.state = DatasetStateCompleted
	}
	return len(r.backlog), nil
}

func (f *FakeScheduler) TouchClaim(_ context.Context, datasetID, token string, _ time.Duration) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[datasetID]
	if !ok || r.token != token {
		return false, nil
	}
	exp := time.Now().Add(f.leaseTTL)
	r.expires = &exp
	return true, nil
}

func (f *FakeScheduler) SetError(_ context.Context, datasetID, token, errMsg string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[datasetID]
	if !ok || r.token != token {
		return nil
	}
	r.errorMsg = errMsg
	return nil
}

func (f *FakeScheduler) FailClaim(_ context.Context, datasetID, token, errMsg string, maxAttempts int, retryBackoff time.Duration) (int, bool, error) {
	f.mu.Lock()
	r, ok := f.rows[datasetID]
	f.mu.Unlock()
	if !ok {
		return 0, false, ErrClaimTokenMismatch
	}
	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.token != token {
		return 0, false, ErrClaimTokenMismatch
	}
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	r.backlog = append(r.backlog, r.inflight...)
	r.inflight = nil
	r.owner, r.token = "", ""
	r.retryCount++
	attempt := r.retryCount
	terminal := attempt >= maxAttempts
	r.errorMsg = errMsg
	if terminal {
		r.state = DatasetStateFailed
		r.expires = nil
		r.currentPhase = "failed"
	} else {
		backoff := retryBackoff
		for i := 1; i < attempt && backoff > 0; i++ {
			backoff *= 2
			if backoff > 10*time.Minute {
				backoff = 10 * time.Minute
				break
			}
		}
		exp := time.Now().Add(backoff)
		r.expires = &exp
		r.state = DatasetStatePending
		r.currentPhase = "retry_wait"
	}
	return attempt, terminal, nil
}

func (f *FakeScheduler) UpdateProgress(_ context.Context, datasetID, token string, progress float64, phase, message string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[datasetID]
	if !ok || r.token != token {
		return nil
	}
	if progress < 0 {
		progress = 0
	}
	if progress > 1 {
		progress = 1
	}
	r.progress = progress
	r.currentPhase = phase
	r.progressMsg = appendProgressMessage(r.progressMsg, message)
	return nil
}

// WithDatasetLock executes fn under the per-dataset write mutex, mirroring the
// MySQL scheduler's dedicated write-fence row. Queue events and lease touches
// remain independent of this fence.
func (f *FakeScheduler) WithDatasetLock(_ context.Context, datasetID string, fn func(claimToken string) error) error {
	f.mu.Lock()
	r, ok := f.rows[datasetID]
	if !ok {
		r = &fakeRow{}
		f.rows[datasetID] = r
	}
	f.mu.Unlock()

	r.writeMu.Lock()
	defer r.writeMu.Unlock()
	f.mu.Lock()
	claimToken := r.token
	f.mu.Unlock()
	return fn(claimToken)
}

// CancelInflight drops the live claim back into the backlog (mirrors MySQL).
func (f *FakeScheduler) CancelInflight(_ context.Context, datasetID, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[datasetID]
	if !ok || r.token == "" {
		return nil
	}
	r.backlog = append(r.backlog, r.inflight...)
	r.inflight = nil
	r.owner, r.token, r.expires = "", "", nil
	r.state = DatasetStatePending
	return nil
}

// TryClaim mirrors the production flow: claim a ready dataset, otherwise reclaim
// an expired lease and claim it.
func (f *FakeScheduler) TryClaim(ctx context.Context) (ClaimResult, bool, error) {
	f.mu.Lock()
	now := time.Now()
	var readyID, expiredID string
	for id, r := range f.rows {
		if r.state != DatasetStateFailed && len(r.backlog) > 0 && (r.expires == nil || !r.expires.After(now)) {
			readyID = id
			break
		}
	}
	if readyID == "" {
		for id, r := range f.rows {
			if r.state != DatasetStateFailed && len(r.inflight) > 0 && (r.expires == nil || !r.expires.After(now)) {
				expiredID = id
				break
			}
		}
	}
	f.mu.Unlock()
	if readyID != "" {
		return f.claimDataset(readyID, false)
	}
	if expiredID != "" {
		return f.claimDataset(expiredID, true)
	}
	return ClaimResult{}, false, nil
}

func (f *FakeScheduler) SubscribeNotify(_ context.Context) (<-chan string, error) {
	return f.notifyCh, nil
}
