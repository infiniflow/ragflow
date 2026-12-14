//go:build desktop

//
// Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//

package syncer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
)

const (
	localSourceDebounce = 3 * time.Second
	// localSourceRescanTick is the safety net: it re-arms watches (a directory
	// created while the watcher was down) and refreshes the availability state.
	// It is cheap — one SELECT plus one stat per source — so it runs often
	// enough that a dropped notification cannot hide for long.
	localSourceRescanTick = time.Minute
)

var localSourceWatcherOnce sync.Once

// startLocalSourceWatcher is the desktop build's answer to "the app was closed
// for three days": an initial catch-up scan plus a filesystem watcher that only
// lowers latency. The scan itself is the source of truth, so a dropped event
// never leaves the index permanently stale.
func startLocalSourceWatcher(ctx context.Context, _ *dao.SyncTaskDAO) {
	localSourceWatcherOnce.Do(func() {
		go runLocalSourceWatcher(ctx)
	})
}

func runLocalSourceWatcher(ctx context.Context) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		common.Warn("local source watcher: filesystem notifications are unavailable", zap.Error(err))
	}
	if watcher != nil {
		defer func() { _ = watcher.Close() }()
	}

	state := newLocalSourceWatcherState()
	// A source created after startup must be watched immediately, not after the
	// next periodic re-check.
	service.SetLocalSourceListener(func() {
		select {
		case state.kick <- struct{}{}:
		default:
		}
	})
	state.reconcile(ctx, watcher)

	rescan := time.NewTicker(localSourceRescanTick)
	defer rescan.Stop()

	for {
		var events <-chan fsnotify.Event
		var errors <-chan error
		if watcher != nil {
			events = watcher.Events
			errors = watcher.Errors
		}
		select {
		case <-ctx.Done():
			return
		case <-rescan.C:
			state.reconcile(ctx, watcher)
		case <-state.kick:
			state.reconcile(ctx, watcher)
		case err := <-errors:
			common.Warn("local source watcher: notification error", zap.Error(err))
			state.scheduleAll(ctx)
		case event := <-events:
			state.observeEvent(ctx, watcher, event)
		case <-state.due():
			state.flush(ctx)
		}
	}
}

// localSourceWatcherState tracks the roots and the debounce timers.
type localSourceWatcherState struct {
	mu      sync.Mutex
	roots   map[string]string      // connector ID -> root path
	pending map[string]time.Time   // connector ID -> earliest due time
	timers  map[string]*time.Timer // connector ID -> debounce timer
	dueCh   chan struct{}
	kick    chan struct{}
}

func newLocalSourceWatcherState() *localSourceWatcherState {
	return &localSourceWatcherState{
		roots:   map[string]string{},
		pending: map[string]time.Time{},
		timers:  map[string]*time.Timer{},
		dueCh:   make(chan struct{}, 1),
		kick:    make(chan struct{}, 1),
	}
}

func (s *localSourceWatcherState) due() <-chan struct{} { return s.dueCh }

// reconcile performs the startup catch-up: it enumerates every local source,
// marks the ones whose root cannot be read, schedules a sync for the ones with
// no task in flight, and (re)arms the watcher.
func (s *localSourceWatcherState) reconcile(ctx context.Context, watcher *fsnotify.Watcher) {
	connectors, err := localSourceConnectors(ctx)
	if err != nil {
		common.Warn("local source watcher: list sources failed", zap.Error(err))
		return
	}

	s.mu.Lock()
	seen := map[string]struct{}{}
	for _, record := range connectors {
		seen[record.id] = struct{}{}
		s.roots[record.id] = record.root
	}
	for id := range s.roots {
		if _, ok := seen[id]; !ok {
			delete(s.roots, id)
		}
	}
	s.mu.Unlock()

	for _, record := range connectors {
		info, statErr := os.Stat(record.root)
		if statErr != nil || !info.IsDir() {
			if record.state != "unreachable" {
				setLocalSourceState(ctx, record.id, "unreachable")
			}
			continue
		}
		if record.state != "" {
			setLocalSourceState(ctx, record.id, "")
		}
		if watcher != nil {
			if err := watchPathRecursive(watcher, record.root); err != nil {
				common.Warn("local source watcher: could not watch root", zap.String("root", record.root), zap.Error(err))
			}
		}
		// Catch up on whatever happened while the process was not running.
		if !hasLocalSourceTaskInFlight(ctx, record.id) {
			scheduleLocalSource(ctx, record.id)
		}
	}
}

// observeEvent turns a filesystem notification into a debounced schedule.
func (s *localSourceWatcherState) observeEvent(ctx context.Context, watcher *fsnotify.Watcher, event fsnotify.Event) {
	if event.Op&fsnotify.Create != 0 {
		if info, err := os.Stat(event.Name); err == nil && info.IsDir() && watcher != nil {
			_ = watchPathRecursive(watcher, event.Name)
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for id, root := range s.roots {
		rel, err := filepath.Rel(root, event.Name)
		if err != nil || rel == ".." || len(rel) > 1 && rel[:2] == ".." {
			continue
		}
		if _, exists := s.pending[id]; !exists {
			s.pending[id] = time.Now().Add(localSourceDebounce)
		}
		if timer, ok := s.timers[id]; ok {
			timer.Stop()
		}
		s.timers[id] = time.AfterFunc(localSourceDebounce, func() {
			select {
			case s.dueCh <- struct{}{}:
			default:
			}
		})
	}
}

// flush schedules a sync for every source whose debounce window has elapsed.
func (s *localSourceWatcherState) flush(ctx context.Context) {
	s.mu.Lock()
	ready := make([]string, 0, len(s.pending))
	now := time.Now()
	for id, at := range s.pending {
		if !now.Before(at) {
			ready = append(ready, id)
			delete(s.pending, id)
		}
	}
	s.mu.Unlock()

	for _, id := range ready {
		common.Info("local source watcher: change detected, scanning now", zap.String("connector_id", id))
		scheduleLocalSource(ctx, id)
	}
}

// scheduleAll is the fallback when notifications are lost or overflow.
func (s *localSourceWatcherState) scheduleAll(ctx context.Context) {
	s.mu.Lock()
	ids := make([]string, 0, len(s.roots))
	for id := range s.roots {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		scheduleLocalSource(ctx, id)
	}
}

// watchPathRecursive arms the watcher for a root and its existing subtree.
func watchPathRecursive(watcher *fsnotify.Watcher, root string) error {
	return filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			if watchErr := watcher.Add(path); watchErr != nil {
				common.Warn("local source watcher: watch failed", zap.String("path", path), zap.Error(watchErr))
			}
		}
		return nil
	})
}

type localSourceRecord struct {
	id    string
	root  string
	state string
}

// localSourceConnectors lists every local source that still needs watching.
func localSourceConnectors(ctx context.Context) ([]localSourceRecord, error) {
	var rows []entity.Connector
	if err := dao.DB.WithContext(ctx).Where("source = ?", syncerconnector.SourceFilesystem).Find(&rows).Error; err != nil {
		return nil, err
	}
	records := make([]localSourceRecord, 0, len(rows))
	for _, row := range rows {
		if !localSourceActive(row.Status) {
			continue
		}
		config, err := common.DecryptConnectorCredentials(row.Config)
		if err != nil {
			continue
		}
		root, _ := config["root"].(string)
		if root == "" {
			continue
		}
		records = append(records, localSourceRecord{id: row.ID, root: root, state: row.SourceState})
	}
	return records, nil
}

// localSourceActive reports whether the source still needs watching.
//
// The scheduled state means "keep scanning" and is stored both as the numeric
// task status and as the legacy word, so both are accepted. A failed scan counts
// as active too: parking it is what turns one bad file into a permanently stale
// dataset, because the parked row also drops out of the watch list and then
// neither a filesystem change nor the periodic re-check can bring it back. A
// local scan is a stat walk of the user's own disk, so retrying costs little.
func localSourceActive(status string) bool {
	status = strings.TrimSpace(status)
	return status == string(entity.TaskStatusSchedule) ||
		strings.EqualFold(status, "SCHEDULE") ||
		status == string(entity.TaskStatusFail)
}

// setLocalSourceState records the observed availability for the UI.
func setLocalSourceState(ctx context.Context, connectorID, state string) {
	if err := dao.NewConnectorDAO().UpdateByID(ctx, dao.DB, connectorID, map[string]interface{}{"source_state": state}); err != nil {
		common.Warn("local source watcher: record state failed", zap.String("connector_id", connectorID), zap.Error(err))
	}
}

// hasLocalSourceTaskInFlight reports whether a sync is already queued.
func hasLocalSourceTaskInFlight(ctx context.Context, connectorID string) bool {
	var count int64
	err := dao.DB.WithContext(ctx).Model(&entity.SyncLogs{}).
		Where("connector_id = ? AND task_type = ? AND status IN ?", connectorID, dao.TaskTypeSync,
			[]string{string(entity.TaskStatusSchedule), string(entity.TaskStatusRunning)}).
		Count(&count).Error
	return err == nil && count > 0
}

// scheduleLocalSource queues one sync task and publishes it. A row that is only
// inserted waits for the next process start, which is the difference between
// "changed a minute ago" and "still stale".
func scheduleLocalSource(ctx context.Context, connectorID string) {
	taskIDs, err := dao.NewConnectorDAO().ScheduleConnectorTasks(ctx, dao.DB, connectorID)
	if err != nil {
		common.Warn("local source watcher: schedule failed", zap.String("connector_id", connectorID), zap.Error(err))
		return
	}
	service.PublishSyncerTasks(taskIDs)
}
