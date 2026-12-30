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
	"fmt"
	"os"
	"path/filepath"
	fsconnector "ragflow/internal/syncer/connector/filesystem"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/service"
	"ragflow/internal/transaction"
)

const (
	// localSourceDebounce coalesces editor bursts after they settle.
	localSourceDebounce = 800 * time.Millisecond
	// localSourceMaxHold caps the sliding debounce window so a continuously
	// written directory (active build logs, rsync) still syncs at least once
	// every few seconds instead of deferring forever.
	localSourceMaxHold = 5 * time.Second
	// localSourceRescanTick checks availability and RefreshFreq cheaply (no
	// directory tree walk) between full watch-set audits.
	localSourceRescanTick = time.Minute
	// localSourceWatchAuditTick diffs the full desired directory watch set
	// against the armed watches, removing watches for deleted/moved folders and
	// removed sources and picking up anything missed by Create events.
	localSourceWatchAuditTick = 5 * time.Minute
)

var localSourceWatcherOnce sync.Once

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
	service.SetLocalSourceListener(func() {
		select {
		case state.kick <- struct{}{}:
		default:
		}
	})
	state.reconcile(ctx, watcher)

	rescan := time.NewTicker(localSourceRescanTick)
	defer rescan.Stop()
	audit := time.NewTicker(localSourceWatchAuditTick)
	defer audit.Stop()

	var events <-chan fsnotify.Event
	var errorsCh <-chan error
	if watcher != nil {
		events, errorsCh = watcher.Events, watcher.Errors
	}
	for {
		due := state.dueCh
		select {
		case <-ctx.Done():
			return
		case <-rescan.C:
			state.refreshAvailability(ctx)
		case <-audit.C:
			state.reconcile(ctx, watcher)
		case <-state.kick:
			fsconnector.InvalidateFilesystemConnectorCache("")
			state.reconcile(ctx, watcher)
		case err, ok := <-errorsCh:
			if !ok {
				errorsCh = nil
				events = nil
				common.Warn("local source watcher: notification channel closed; falling back to periodic scans")
				continue
			}
			common.Warn("local source watcher: notification error (queue overflow?); scheduling a rescan", zap.Error(err))
			state.markOverflow()
			state.scheduleAllDebounced()
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			state.observeEvent(ctx, watcher, ev)
		case <-due:
			state.flush(ctx)
		}
	}
}

type localSourceWatcherState struct {
	mu           sync.Mutex
	sources      map[string]localSourceRecord // connector ID -> source settings
	pending      map[string]time.Time         // connector ID -> next due time
	firstPending map[string]time.Time         // connector ID -> first dirty time (for maxHold)
	timers       map[string]*time.Timer       // connector ID -> debounce timer
	matchers     map[string]*fsconnector.FilesystemIgnore
	dueCh        chan struct{}
	kick         chan struct{}
}

func newLocalSourceWatcherState() *localSourceWatcherState {
	return &localSourceWatcherState{
		sources:      map[string]localSourceRecord{},
		pending:      map[string]time.Time{},
		firstPending: map[string]time.Time{},
		timers:       map[string]*time.Timer{},
		matchers:     map[string]*fsconnector.FilesystemIgnore{},
		dueCh:        make(chan struct{}, 1),
		kick:         make(chan struct{}, 1),
	}
}

func (s *localSourceWatcherState) matcherFor(record localSourceRecord) *fsconnector.FilesystemIgnore {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.matchers[record.id]; ok {
		return m
	}
	m := fsconnector.CompileFilesystemIgnore(record.ignore, record.respectGitignore, record.allowHidden, record.root)
	s.matchers[record.id] = m
	return m
}

// reconcile performs startup catch-up and full watch-set reconciliation (Add
// and Remove diffs against currently armed watches).
func (s *localSourceWatcherState) syncSourceRecords(connectors []localSourceRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := make(map[string]struct{}, len(connectors))
	for _, record := range connectors {
		seen[record.id] = struct{}{}
		s.sources[record.id] = record
	}
	for id := range s.sources {
		if _, ok := seen[id]; !ok {
			localSourceWatchDegraded.Delete(id)
			delete(s.sources, id)
			delete(s.matchers, id)
			if t, ok := s.timers[id]; ok {
				t.Stop()
				delete(s.timers, id)
			}
			delete(s.pending, id)
			delete(s.firstPending, id)
		}
	}
}

func refreshLocalSourceAvailability(ctx context.Context, record localSourceRecord) bool {
	if info, statErr := os.Stat(record.root); statErr != nil || !info.IsDir() {
		if record.state != "unreachable" {
			setLocalSourceState(ctx, record.id, "unreachable")
		}
		return false
	}
	if record.rootIdentity != "" {
		current := fsconnector.RootIdentity(record.root)
		if current == "" || current != record.rootIdentity {
			if record.state != "replaced" {
				setLocalSourceState(ctx, record.id, "replaced")
			}
			return false
		}
	}
	if record.state != "" {
		setLocalSourceState(ctx, record.id, "")
	}
	return true
}

func (s *localSourceWatcherState) reconcile(ctx context.Context, watcher *fsnotify.Watcher) {
	connectors, err := localSourceConnectors(ctx)
	if err != nil {
		common.Warn("local source watcher: list sources failed", zap.Error(err))
		return
	}
	s.syncSourceRecords(connectors)

	desiredDirs := map[string]struct{}{}
	for _, record := range connectors {
		if !refreshLocalSourceAvailability(ctx, record) {
			continue
		}
		if watcher != nil {
			m := s.matcherFor(record)
			collectSourceWatchDirs(record, m, desiredDirs)
		}
		// Catch up on changes made while the app was closed. Only a RUNNING task
		// blocks this.
		if hasLocalSourceRunningTask(ctx, record.id) {
			continue
		}
		if scheduled, due := localSourceScheduledTaskDue(ctx, record); scheduled {
			if due {
				scheduleLocalSource(ctx, record.id)
			}
			continue
		}
		scheduleLocalSource(ctx, record.id)
	}

	if watcher != nil {
		diffSourceWatches(watcher, connectors, desiredDirs)
	}
}

// refreshAvailability runs on the frequent lightweight tick: it only stats
// roots and refreshes availability/source_state without walking directory
// trees or re-adding watches.
func (s *localSourceWatcherState) refreshAvailability(ctx context.Context) {
	connectors, err := localSourceConnectors(ctx)
	if err != nil {
		return
	}
	s.syncSourceRecords(connectors)
	for _, record := range connectors {
		refreshLocalSourceAvailability(ctx, record)
	}
}

func pathWithinRoot(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

var localSourceWatchDegraded sync.Map // connector ID -> human-readable reason

// LocalSourceWatchDegradedStatus reports whether live filesystem watching for
// this connector currently has failures (and is falling back to periodic
// scans), together with the reason for display in the UI.
func LocalSourceWatchDegradedStatus(connectorID string) (bool, string) {
	if v, ok := localSourceWatchDegraded.Load(connectorID); ok {
		if s, ok := v.(string); ok && s != "" {
			return true, s
		}
	}
	return false, ""
}

func diffSourceWatches(watcher *fsnotify.Watcher, sources []localSourceRecord, desired map[string]struct{}) {
	armed := map[string]struct{}{}
	for _, p := range watcher.WatchList() {
		armed[p] = struct{}{}
	}
	// Never touch watches outside the roots this watcher manages.
	managed := func(p string) bool {
		for _, rec := range sources {
			if pathWithinRoot(rec.root, p) {
				return true
			}
		}
		return false
	}
	for p := range armed {
		if managed(p) {
			if _, keep := desired[p]; !keep {
				if err := watcher.Remove(p); err != nil {
					common.Warn("local source watcher: remove stale watch failed", zap.String("path", p), zap.Error(err))
				}
			}
		}
	}
	addFailures := 0
	failReasons := map[string]map[string]bool{}
	recordFailure := func(p string, err error) {
		for _, rec := range sources {
			if pathWithinRoot(rec.root, p) {
				if failReasons[rec.id] == nil {
					failReasons[rec.id] = map[string]bool{}
				}
				failReasons[rec.id][err.Error()] = true
			}
		}
	}
	for p := range desired {
		if _, ok := armed[p]; !ok {
			if err := watcher.Add(p); err != nil {
				addFailures++
				recordFailure(p, err)
			}
		}
	}
	for _, rec := range sources {
		if errs := failReasons[rec.id]; len(errs) > 0 {
			msgs := make([]string, 0, len(errs))
			for m := range errs {
				msgs = append(msgs, m)
			}
			sort.Strings(msgs)
			reason := fmt.Sprintf("live file watching failed for some directories (%s); periodic fallback scans still run", strings.Join(msgs, "; "))
			localSourceWatchDegraded.Store(rec.id, reason)
		} else {
			localSourceWatchDegraded.Delete(rec.id)
		}
	}
	if addFailures > 0 {
		common.Warn("local source watcher: could not watch all directories; some directories fall back to periodic scans. On Linux raise fs.inotify.max_user_watches if ENOSPC; on macOS raise file descriptor limits.")
	}
}

func collectSourceWatchDirs(record localSourceRecord, m *fsconnector.FilesystemIgnore, out map[string]struct{}) {
	rootClean := filepath.Clean(record.root)
	_ = filepath.WalkDir(rootClean, func(p string, entry os.DirEntry, err error) error {
		if err != nil {
			// Unreadable subtree: skip watch there, scan surfaces the error.
			return nil
		}
		if !entry.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(rootClean, p)
		if relErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash != "." {
			if !record.recursive {
				return filepath.SkipDir
			}
			if ignored, _ := m.Ignored(relSlash, entry.Name(), true); ignored {
				return filepath.SkipDir
			}
		}
		out[p] = struct{}{}
		if relSlash == "." && !record.recursive {
			return filepath.SkipDir
		}
		return nil
	})
}

// observeEvent filters events, invalidates Carry digests immediately for dirty
// paths, and records a maxHold-capped debounced sync.
func (s *localSourceWatcherState) observeEvent(ctx context.Context, watcher *fsnotify.Watcher, event fsnotify.Event) {
	// Drop pure metadata / read notifications (Access/Chmod) so hashing and
	// reading files never self-trigger a sync.
	if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename) == 0 {
		return
	}

	s.mu.Lock()
	records := make([]localSourceRecord, 0, len(s.sources))
	for _, record := range s.sources {
		records = append(records, record)
	}
	s.mu.Unlock()

	for _, record := range records {
		rel, err := filepath.Rel(record.root, event.Name)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		relSlash := filepath.ToSlash(rel)
		name := filepath.Base(event.Name)
		m := s.matcherFor(record)

		info, statErr := os.Stat(event.Name)
		isDir := statErr == nil && info.IsDir()
		ruleFile := name == ".gitignore" || name == ".ragflowignore"

		if !ruleFile {
			if ignored, _ := m.Ignored(relSlash, name, isDir); ignored {
				continue
			}
			if !record.recursive && strings.Contains(relSlash, "/") {
				continue
			}
		} else {
			// An ignore-file edit changes admission: drop cached rules now.
			m.InvalidateAll()
		}

		// Invalidate Carry content-hash entries right away (not after debounce)
		// so any scan racing between event and flush cannot reuse stale hashes.
		fsconnector.NotifyFilesystemChanged(record.root, event.Name, isDir, false)

		// Arm watches for a newly created subdirectory subtree immediately.
		if event.Op&fsnotify.Create != 0 && watcher != nil && record.recursive && isDir && relSlash != "." {
			_ = filepath.WalkDir(event.Name, func(p string, d os.DirEntry, walkErr error) error {
				if walkErr != nil || !d.IsDir() {
					return nil
				}
				relToRoot, relErr := filepath.Rel(record.root, p)
				if relErr != nil {
					return nil
				}
				relToRootSlash := filepath.ToSlash(relToRoot)
				if ignored, _ := m.Ignored(relToRootSlash, d.Name(), true); ignored {
					return filepath.SkipDir
				}
				if err := watcher.Add(p); err != nil {
					common.Warn("local source watcher: watch new directory failed", zap.String("path", p), zap.Error(err))
				}
				return nil
			})
		}

		s.mu.Lock()
		now := time.Now()
		first, exists := s.firstPending[record.id]
		if !exists {
			first = now
			s.firstPending[record.id] = now
		}
		due := now.Add(localSourceDebounce)
		if capAt := first.Add(localSourceMaxHold); due.After(capAt) {
			due = capAt
		}
		s.pending[record.id] = due
		if timer, ok := s.timers[record.id]; ok {
			timer.Stop()
		}
		delay := time.Until(due)
		if delay < 0 {
			delay = 0
		}
		id := record.id
		s.timers[id] = time.AfterFunc(delay, func() {
			select {
			case s.dueCh <- struct{}{}:
			default:
			}
		})
		s.mu.Unlock()
	}
}

func (s *localSourceWatcherState) flush(ctx context.Context) {
	s.mu.Lock()
	ready := make([]string, 0, len(s.pending))
	now := time.Now()
	for id, at := range s.pending {
		if !now.Before(at) {
			ready = append(ready, id)
			delete(s.pending, id)
			delete(s.firstPending, id)
			if t, ok := s.timers[id]; ok {
				t.Stop()
				delete(s.timers, id)
			}
		}
	}
	s.mu.Unlock()

	for _, id := range ready {
		common.Info("local source watcher: change detected, scanning now", zap.String("connector_id", id))
		scheduleLocalSource(ctx, id)
	}
}

// markOverflow invalidates cached content hashes for every watched source.
func (s *localSourceWatcherState) markOverflow() {
	s.mu.Lock()
	roots := make([]string, 0, len(s.sources))
	ids := make([]string, 0, len(s.sources))
	for _, rec := range s.sources {
		roots = append(roots, rec.root)
		ids = append(ids, rec.id)
	}
	s.mu.Unlock()
	for i, root := range roots {
		fsconnector.NotifyFilesystemChanged(root, root, true, true)
		localSourceWatchDegraded.Store(ids[i], "filesystem event queue overflowed; full rescan scheduled")
	}
}

func (s *localSourceWatcherState) scheduleAllDebounced() {
	s.mu.Lock()
	defer s.mu.Unlock()
	due := time.Now().Add(localSourceMaxHold)
	for id := range s.sources {
		if _, ok := s.pending[id]; !ok {
			s.pending[id] = due
			s.firstPending[id] = time.Now()
			if timer, ok := s.timers[id]; ok {
				timer.Stop()
			}
			s.timers[id] = time.AfterFunc(localSourceMaxHold, func() {
				select {
				case s.dueCh <- struct{}{}:
				default:
				}
			})
		}
	}
}

type localSourceRecord struct {
	id               string
	root             string
	state            string
	rootIdentity     string
	recursive        bool
	ignore           []string
	respectGitignore bool
	allowHidden      bool
	refreshFreq      int64
}

func localSourceConnectors(ctx context.Context) ([]localSourceRecord, error) {
	var rows []entity.Connector
	if err := dao.DB.WithContext(ctx).Where("source = ?", fsconnector.SourceFilesystem).Find(&rows).Error; err != nil {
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
		recursive, ignore, respectGitignore, allowHidden := fsconnector.SourceRules(config)
		records = append(records, localSourceRecord{
			id:               row.ID,
			root:             root,
			state:            row.SourceState,
			rootIdentity:     row.RootIdentity,
			recursive:        recursive,
			ignore:           ignore,
			respectGitignore: respectGitignore,
			allowHidden:      allowHidden,
			refreshFreq:      row.RefreshFreq,
		})
	}
	return records, nil
}

func localSourceActive(status string) bool {
	status = strings.TrimSpace(status)
	return status == string(entity.TaskStatusSchedule) ||
		strings.EqualFold(status, "SCHEDULE") ||
		status == string(entity.TaskStatusFail) ||
		status == string(entity.TaskStatusRunning)
}

func setLocalSourceState(ctx context.Context, connectorID, state string) {
	if err := dao.NewConnectorDAO().UpdateByID(ctx, dao.DB, connectorID, map[string]interface{}{"source_state": state}); err != nil {
		common.Warn("local source watcher: record state failed", zap.String("connector_id", connectorID), zap.Error(err))
	}
}

func localSourceScheduledTaskDue(ctx context.Context, record localSourceRecord) (bool, bool) {
	var task entity.SyncLogs
	err := dao.DB.WithContext(ctx).
		Where("connector_id = ? AND task_type = ? AND status = ?", record.id, dao.TaskTypeSync, string(entity.TaskStatusSchedule)).
		Order("update_date ASC").
		First(&task).Error
	if err != nil {
		return false, false
	}
	if task.UpdateDate == nil {
		return true, true
	}
	if record.refreshFreq <= 0 {
		return true, false
	}
	dueAt := task.UpdateDate.Add(time.Duration(record.refreshFreq) * time.Minute)
	return true, !time.Now().Before(dueAt)
}

func hasLocalSourceRunningTask(ctx context.Context, connectorID string) bool {
	var count int64
	err := dao.DB.WithContext(ctx).Model(&entity.SyncLogs{}).
		Where("connector_id = ? AND task_type = ? AND status = ?", connectorID, dao.TaskTypeSync,
			string(entity.TaskStatusRunning)).
		Count(&count).Error
	return err == nil && count > 0
}

func scheduleLocalSource(ctx context.Context, connectorID string) {
	taskIDs, err := transaction.ScheduleLocalSourceTasks(ctx, dao.DB, connectorID)
	if err != nil {
		common.Warn("local source watcher: schedule failed", zap.String("connector_id", connectorID), zap.Error(err))
		return
	}
	service.PublishSyncerTasks(taskIDs)
}
