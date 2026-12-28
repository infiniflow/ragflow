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
	"sort"
	"sync"
	"time"

	"ragflow/internal/dao"
	"ragflow/internal/service"
	syncerconnector "ragflow/internal/syncer/connector"
)

// ETA status values surfaced to the desktop UI.
const (
	EtaDone    = "done"
	EtaUnknown = "unknown"
	EtaStalled = "stalled"
	EtaRough   = "rough"
	EtaGood    = "good"
)

// etaEstimator is a pure progress/ETA model decoupled from I/O and clock
// and goroutines so every rule is unit-testable with a simulated clock:
//   - byte-weighted denominator when known (one 2 GB PDF cannot skew item ETA);
//   - zero-advance ticks never feed the rate EWMA (large files report bytes on
//     completion, feeding 0 while chewing on a big file collapses the rate);
//   - <5s elapsed or <2% complete -> unknown ETA; <10% -> rough; >=10% -> good;
//   - no progress for stallAfter -> "stalled" (never invent an ETA, including at
//     0/N where a stuck run used to hide forever as "estimating");
//   - displayed ETA moves at most +-20% per step;
//   - skipped and failed files advance completion so a scan reaches 100%.
type etaEstimator struct {
	phase        string
	phaseStart   time.Time
	totalItems   int64
	totalBytes   int64
	doneItems    int64
	doneBytes    int64
	added        int64
	updated      int64
	skipped      int64
	failed       int64
	rate         float64
	rateReady    bool
	lastSample   int64
	lastSampleAt time.Time
	lastProgress time.Time
	shownETA     float64
	hasShownETA  bool
	inFlight     map[string]inFlightFile
}

type inFlightFile struct {
	name      string
	size      int64
	startedAt time.Time
}

func newEtaEstimator() *etaEstimator {
	return &etaEstimator{inFlight: map[string]inFlightFile{}}
}

func (e *etaEstimator) beginPhase(name string, now time.Time, totalItems, totalBytes int64) {
	e.phase = name
	e.phaseStart = now
	e.totalItems = totalItems
	e.totalBytes = totalBytes
	e.doneItems = 0
	e.doneBytes = 0
	e.rate = 0
	e.rateReady = false
	e.lastSample = 0
	e.lastSampleAt = now
	e.lastProgress = now
	e.shownETA = 0
	e.hasShownETA = false
	e.inFlight = map[string]inFlightFile{}
}

func (e *etaEstimator) useBytes() (done, total int64) {
	if e.totalBytes > 0 {
		return e.doneBytes, e.totalBytes
	}
	return e.doneItems, e.totalItems
}

func (e *etaEstimator) fileStart(key, name string, size int64, now time.Time) {
	e.inFlight[key] = inFlightFile{name: name, size: size, startedAt: now}
}

// fileDone records a finished unit of work regardless of whether it succeeded,
// was skipped or failed (drained work reaches the denominator).
func (e *etaEstimator) fileDone(key string, size int64, action string, isErr bool, now time.Time) {
	if _, present := e.inFlight[key]; present {
		delete(e.inFlight, key)
	}
	if size < 0 {
		size = 0
	}
	e.doneItems++
	e.doneBytes += size
	e.lastProgress = now
	switch action {
	case service.DocumentActionAdded:
		e.added++
	case service.DocumentActionUpdated:
		e.updated++
	case service.DocumentActionSkipped:
		e.skipped++
	}
	if isErr {
		e.failed++
	}
}

type LocalSourceProgressSnapshot struct {
	Phase        string   `json:"phase"`
	Percent      float64  `json:"percent"`
	PercentKnown bool     `json:"percent_known"`
	ETASeconds   float64  `json:"eta_seconds"`
	ETAStatus    string   `json:"eta_status"`
	DoneItems    int64    `json:"done_items"`
	TotalItems   int64    `json:"total_items"`
	DoneBytes    int64    `json:"done_bytes"`
	TotalBytes   int64    `json:"total_bytes"`
	Added        int64    `json:"added"`
	Updated      int64    `json:"updated"`
	Skipped      int64    `json:"skipped"`
	Failed       int64    `json:"failed"`
	WaitingOn    []string `json:"waiting_on"`
	Running      bool     `json:"running"`
	UpdatedAt    int64    `json:"updated_at"`
	ErrorMessage string   `json:"error_message,omitempty"`
}

func (e *etaEstimator) applyETASmoothing(raw float64) float64 {
	if e.hasShownETA {
		low, high := 0.8*e.shownETA, 1.2*e.shownETA
		if raw < low {
			raw = low
		}
		if raw > high {
			raw = high
		}
	}
	e.shownETA = raw
	e.hasShownETA = true
	return raw
}

func (e *etaEstimator) snapshot(now time.Time, pollInterval time.Duration) LocalSourceProgressSnapshot {
	done, total := e.useBytes()
	elapsed := now.Sub(e.phaseStart).Seconds()
	if elapsed < 0 {
		elapsed = 0
	}

	// Feed EWMA only on forward progress with a non-trivial sample interval.
	if done > e.lastSample {
		dt := now.Sub(e.lastSampleAt).Seconds()
		if dt >= 0.05 {
			inst := float64(done-e.lastSample) / dt
			if !e.rateReady || e.rate <= 0 {
				e.rate = inst
			} else {
				e.rate = 0.2*inst + 0.8*e.rate
			}
			e.rateReady = true
			e.lastSample = done
			e.lastSampleAt = now
		}
	}

	snap := LocalSourceProgressSnapshot{
		Phase:      e.phase,
		DoneItems:  e.doneItems,
		TotalItems: e.totalItems,
		DoneBytes:  e.doneBytes,
		TotalBytes: e.totalBytes,
		Added:      e.added,
		Updated:    e.updated,
		Skipped:    e.skipped,
		Failed:     e.failed,
		ETAStatus:  EtaUnknown,
		UpdatedAt:  now.UnixMilli(),
	}
	if total > 0 {
		snap.PercentKnown = true
		pct := float64(done) * 100 / float64(total)
		if pct > 100 {
			pct = 100
		}
		snap.Percent = pct
	}

	stallAfter := 3 * pollInterval
	if stallAfter < 15*time.Second {
		stallAfter = 15 * time.Second
	}
	sinceProgress := now.Sub(e.lastProgress)

	switch {
	case total <= 0:
		if e.phase == "done" || e.phase == "error" || e.doneItems > 0 || (now.Sub(e.phaseStart) > 2*time.Second && e.phase == "scan") {
			snap.ETAStatus = EtaDone
		}
	case done >= total:
		snap.ETAStatus = EtaDone
		snap.ETASeconds = 0
	case elapsed >= 5 && sinceProgress > stallAfter:
		snap.ETAStatus = EtaStalled
		snap.ETASeconds = -1
	case elapsed < 5:
		snap.ETASeconds = -1
	default:
		fraction := float64(done) / float64(total)
		if fraction < 0.02 || !e.rateReady || e.rate <= 0 {
			snap.ETASeconds = -1
		} else {
			raw := float64(total-done) / e.rate
			raw = e.applyETASmoothing(raw)
			if raw < 0.5 {
				raw = 0.5
			}
			snap.ETASeconds = raw
			if fraction < 0.10 {
				snap.ETAStatus = EtaRough
			} else {
				snap.ETAStatus = EtaGood
			}
		}
	}

	// Tail visibility: name up to 3 oldest in-flight files so a slow 200MB PDF
	// or a stuck read is visible rather than looking like a hung bar.
	type item struct {
		name string
		at   time.Time
	}
	items := make([]item, 0, len(e.inFlight))
	for _, v := range e.inFlight {
		items = append(items, item{name: v.name, at: v.startedAt})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].at.Before(items[j].at) })
	limit := len(items)
	if limit > 3 {
		limit = 3
	}
	for i := 0; i < limit; i++ {
		snap.WaitingOn = append(snap.WaitingOn, items[i].name)
	}
	if snap.WaitingOn == nil {
		snap.WaitingOn = []string{}
	}
	return snap
}

type localProgressTracker struct {
	mu     sync.Mutex
	est    *etaEstimator
	errMsg string
	runSeq int64
}

type localProgressState struct {
	mu     sync.Mutex
	byConn map[string]*localProgressTracker
	byTask map[string]*localProgressTracker
}

var localProgressStore = &localProgressState{
	byConn: map[string]*localProgressTracker{},
	byTask: map[string]*localProgressTracker{},
}

func (s *localProgressState) trackerFor(connectorID string, create bool) *localProgressTracker {
	if connectorID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if tr, ok := s.byConn[connectorID]; ok {
		return tr
	}
	if !create {
		return nil
	}
	tr := &localProgressTracker{est: newEtaEstimator()}
	tr.est.phase = "idle"
	s.byConn[connectorID] = tr
	return tr
}

func localProgressSessionBegin(taskContext dao.SyncTaskContext, session syncerconnector.SyncSession) {
	tr := localProgressStore.trackerFor(taskContext.Connector.ID, true)
	var totalItems, totalBytes int64
	if totals, ok := session.(interface{ ProgressTotals() (int, int64) }); ok {
		items, bytes := totals.ProgressTotals()
		totalItems, totalBytes = int64(items), bytes
	}
	tr.mu.Lock()
	tr.est.beginPhase("sync", time.Now(), totalItems, totalBytes)
	tr.errMsg = ""
	tr.mu.Unlock()
	localProgressStore.mu.Lock()
	localProgressStore.byTask[taskContext.Task.ID] = tr
	localProgressStore.mu.Unlock()
}

func localProgressTaskStart(taskContext dao.SyncTaskContext) {
	if taskContext.Task.TaskType == dao.TaskTypePrune {
		tr := localProgressStore.trackerFor(taskContext.Connector.ID, true)
		tr.mu.Lock()
		tr.est.beginPhase("prune", time.Now(), 0, 0)
		tr.mu.Unlock()
		localProgressStore.mu.Lock()
		localProgressStore.byTask[taskContext.Task.ID] = tr
		localProgressStore.mu.Unlock()
	}
}

func localProgressRunEnd(taskContext dao.SyncTaskContext, runErr error) {
	localProgressStore.mu.Lock()
	tr := localProgressStore.byTask[taskContext.Task.ID]
	delete(localProgressStore.byTask, taskContext.Task.ID)
	localProgressStore.mu.Unlock()
	if tr == nil {
		tr = localProgressStore.trackerFor(taskContext.Connector.ID, false)
	}
	if tr == nil {
		return
	}
	tr.mu.Lock()
	tr.est.phase = "done"
	tr.est.inFlight = map[string]inFlightFile{}
	if runErr != nil {
		tr.est.phase = "error"
		tr.errMsg = runErr.Error()
	} else {
		tr.errMsg = ""
	}
	tr.mu.Unlock()
}

func localProgressFileStart(taskContext dao.SyncTaskContext, sd syncerconnector.SourceDocument) {
	tr := localProgressStore.trackerFor(taskContext.Connector.ID, false)
	if tr == nil {
		return
	}
	loc := sd.Locator
	if loc == "" {
		loc = sd.SemanticIdentifier
	}
	tr.mu.Lock()
	tr.est.fileStart(sd.SourceID, loc, sd.SizeBytes, time.Now())
	tr.mu.Unlock()
}

func localProgressFileDone(taskContext dao.SyncTaskContext, sd syncerconnector.SourceDocument, res service.DocumentUpsertResult, runErr error) {
	tr := localProgressStore.trackerFor(taskContext.Connector.ID, false)
	if tr == nil {
		return
	}
	action := res.Action
	if action == "" {
		action = service.DocumentActionSkipped
	}
	tr.mu.Lock()
	tr.est.fileDone(sd.SourceID, sd.SizeBytes, action, runErr != nil, time.Now())
	tr.mu.Unlock()
}

// SnapshotLocalSourceProgress returns the current progress snapshot for a source.
func SnapshotLocalSourceProgress(connectorID string) LocalSourceProgressSnapshot {
	return snapshotLocalProgress(connectorID)
}

func snapshotLocalProgress(connectorID string) LocalSourceProgressSnapshot {
	tr := localProgressStore.trackerFor(connectorID, false)
	if tr == nil {
		return LocalSourceProgressSnapshot{Phase: "idle", ETAStatus: EtaUnknown, WaitingOn: []string{}}
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	snap := tr.est.snapshot(time.Now(), time.Second)
	snap.ErrorMessage = tr.errMsg
	switch snap.Phase {
	case "done":
		snap.Running = false
		snap.Percent = 100
		snap.PercentKnown = true
	case "sync", "prune", "scan":
		snap.Running = true
	}
	return snap
}
