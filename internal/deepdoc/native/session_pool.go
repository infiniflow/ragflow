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

//go:build cgo

package native

// session_pool.go — shared ONNX session pool for all recognizers.
//
// RunDLA / RunTSR / RunOCRRec (fixed-shape) and RunDet (variable-shape DB
// detector) all load an ONNX session per call. A long document pays that setup
// cost per region/page even though every call uses the same shapes within a
// model. This pool caches one session per (model signature) tuple and hands it
// back between calls.
//
// Sessions are pooled, not shared concurrently: a session's underlying ONNX
// handle is not safe for concurrent use, so a single session must never be
// touched by two goroutines at once. (Each Run allocates its own input/output
// tensors and frees them before returning; the constraint is about the handle,
// not any pinned buffer.) Get returns a
// session owned by the caller until release is called; release returns it to
// the pool for reuse. This keeps the Get/Run/Release window single-owner, which
// is what makes reuse safe under the page/region worker pools.
//
// The pool is generic over the key type K and the pooled session type V so both
// the fixed-shape recognizers (DLA/TSR/OCR-rec, recSession) and the
// variable-shape detector (detSession) share one implementation. Two bounds
// apply:
//   - maxKeys caps the number of distinct key-pools; when exceeded the
//     least-recently-used key-pool is evicted and its idle sessions Destroyed
//     (bounds memory for the variable-shape detector, which can see many
//     distinct page sizes).
//   - maxFree caps idle sessions retained per key-pool; extras are Destroyed on
//     release instead of pooled. A maxFree / maxKeys of 0 means unbounded — the
//     degenerate case for the fixed-shape recognizers, whose key set is tiny.

import (
	"context"
	"log"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	doctype "ragflow/internal/deepdoc/parser/type"
)

// pooledSession is the minimal contract the pool needs from any cached ONNX
// session: release its resources, and report/mark the poisoned flag set when a
// Run is force-terminated via context (ORT does not guarantee reuse safety
// after a termination, so the pool must Destroy rather than re-Put).
type pooledSession interface {
	Destroy()
	isPoisoned() bool
	markPoisoned()
}

// sessionKeyPool holds reusable sessions for one key.
type idleSession[V pooledSession] struct {
	sess V
	at   time.Time // when it became idle
}

type sessionKeyPool[V pooledSession] struct {
	mu   sync.Mutex
	live bool // false once evicted; checked-out sessions self-Destroy on release
	free []idleSession[V]
}

// sessionPool is a generic reusable ONNX session pool keyed by K, storing
// values of type V (any pooledSession).
type sessionPool[K comparable, V pooledSession] struct {
	mu       sync.Mutex
	pools    map[K]*sessionKeyPool[V]
	lru      []K // front = least-recently-used
	maxKeys  int
	maxFree  atomic.Int32
	idleKeep atomic.Int32
}

func newSessionPool[K comparable, V pooledSession](maxKeys, maxFree int) *sessionPool[K, V] {
	p := &sessionPool[K, V]{
		pools:   make(map[K]*sessionKeyPool[V]),
		maxKeys: maxKeys,
	}
	p.maxFree.Store(int32(maxFree))
	// Register this pool with the adaptive idle budget. The callback destroys
	// idle sessions oldest-first, keeping the newest minIdleKeep. It is a no-op
	// unless the EE GPU path installed a budget at startup.
	registerIdlePruner(func(maxAge time.Duration, maxCount int) int {
		return p.pruneIdle(maxAge, maxCount)
	})
	return p
}

// pruneIdle destroys idle sessions older than maxAge, oldest-first, keeping
// the newest minIdleKeep idle sessions in every key-pool. maxCount<=0 means no
// count limit. Returns the number destroyed.
func (p *sessionPool[K, V]) pruneIdle(maxAge time.Duration, maxCount int) int {
	idleBudget.mu.Lock()
	keep := idleBudget.cfg.minIdleKeep
	idleBudget.mu.Unlock()
	// A per-type idleKeep (calibrated or default) is the number of sessions
	// this pool retains under backpressure force-pruning. It is deliberately
	// SEPARATE from maxFree: maxFree is the release-path ceiling (steady-state
	// idle count), while idleKeep is the emergency floor. Using maxFree here
	// would make pruneIdle a no-op (len(free) <= maxFree already), disabling
	// the janitor's ability to free arenas at high water. When idleKeep is
	// unset (0), fall back to the global minIdleKeep for backwards compat.
	if n := int(p.idleKeep.Load()); n > 0 {
		keep = n
	}

	var victims []V
	now := time.Now()
	p.mu.Lock()
	for _, kp := range p.pools {
		kp.mu.Lock()
		// free is append-ordered: index 0 is oldest, end is newest.
		// Walk oldest-first, protecting the newest `keep` entries.
		eligible := len(kp.free) - keep
		if eligible < 0 {
			eligible = 0
		}
		for i := 0; i < eligible && (maxCount <= 0 || len(victims) < maxCount); {
			e := kp.free[i]
			if maxAge > 0 && now.Sub(e.at) <= maxAge {
				break // oldest not old enough; the rest are newer
			}
			victims = append(victims, e.sess)
			kp.free = append(kp.free[:i], kp.free[i+1:]...)
			eligible--
		}
		kp.mu.Unlock()
	}
	p.mu.Unlock()

	for _, v := range victims {
		v.Destroy()
		noteIdleRemoved()
	}
	return len(victims)
}

// Get returns a reusable session for key, constructing one with newFn on a pool
// miss, plus a release func. The caller must call release exactly once. A
// poisoned session is Destroyed on release rather than pooled (ORT does not
// guarantee reuse safety after a forced termination).
//
// Get acquires the INNER in-process inference budget (doctype.AcquireLocal)
// before handing out a session, which bounds concurrent on-device ONNX Runs.
// The OUTER budget (doctype.AcquireInference) is acquired by the parser call
// wrappers and bounds every backend including remote clients.
func (p *sessionPool[K, V]) Get(ctx context.Context, key K, newFn func() (V, error)) (V, func(), error) {
	if err := doctype.AcquireLocal(ctx); err != nil {
		var zero V
		return zero, nil, err
	}
	slotReturned := false
	returnSlot := func() {
		if slotReturned {
			return
		}
		slotReturned = true
		doctype.ReleaseLocal()
	}

	p.mu.Lock()
	kp := p.pools[key]
	if kp == nil {
		if p.maxKeys > 0 && len(p.pools) >= p.maxKeys {
			p.evictLRU()
		}
		kp = &sessionKeyPool[V]{live: true}
		p.pools[key] = kp
		p.lru = append(p.lru, key)
	} else {
		p.touchLRU(key)
	}
	p.mu.Unlock()

	kp.mu.Lock()
	var s V
	if n := len(kp.free); n > 0 {
		s = kp.free[n-1].sess
		kp.free = kp.free[:n-1]
		noteIdleRemoved()
	}
	kp.mu.Unlock()

	if isNil(s) {
		var err error
		s, err = newFn()
		if err != nil {
			returnSlot()
			var zero V
			return zero, nil, err
		}
	}

	release := func() {
		defer returnSlot()
		if s.isPoisoned() {
			s.Destroy()
			return
		}
		kp.mu.Lock()
		// shouldPoolIdle() atomically check-and-reserves an idle slot, so it
		// MUST be the last condition: if it returns true the session is always
		// retained below. Placing it earlier (or adding a noteIdleRemoved() in
		// the else branch) would either double-count or wrongly decrement the
		// global counter when kp.live is false and it was never called.
		maxFree := p.maxFree.Load()
		if kp.live && (maxFree <= 0 || int32(len(kp.free)) < maxFree) && shouldPoolIdle() {
			kp.free = append(kp.free, idleSession[V]{sess: s, at: time.Now()})
			kp.mu.Unlock()
		} else {
			kp.mu.Unlock()
			s.Destroy()
		}
	}
	return s, release, nil
}

// isNil reports whether a generic pooledSession value is its zero value (a nil
// pointer). Every pooled type is a pointer, so reflection's IsNil is safe here.
// newFn only runs on a miss.
func isNil[V pooledSession](v V) bool {
	rv := reflect.ValueOf(v)
	return rv.IsNil()
}

// SetIdleKeep sets the per-type floor retained under force pruning. Zero means
// "unset" and falls back to the global minIdleKeep. The calibrated session
// budget applies this at startup (default 6/2/2/2, JSON-overridable).
func (p *sessionPool[K, V]) SetIdleKeep(n int) {
	p.idleKeep.Store(int32(n))
}

// SetMaxFree updates the idle-session retention cap at runtime. Used by the
// calibrated session budget to apply a measured quota after startup.
func (p *sessionPool[K, V]) SetMaxFree(n int) {
	p.maxFree.Store(int32(n))
}

// KeyCount returns the number of distinct key-pools currently live. Used by
// tests that assert the pool set is bounded.
func (p *sessionPool[K, V]) KeyCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.pools)
}

// touchLRU moves key to the most-recently-used end. Caller holds p.mu.
func (p *sessionPool[K, V]) touchLRU(key K) {
	for i, k := range p.lru {
		if k == key {
			p.lru = append(p.lru[:i], p.lru[i+1:]...)
			p.lru = append(p.lru, k)
			return
		}
	}
}

// evictLRU drops the least-recently-used key-pool and destroys its idle
// sessions. Caller holds p.mu.
func (p *sessionPool[K, V]) evictLRU() {
	if len(p.lru) == 0 {
		return
	}
	evict := p.lru[0]
	p.lru = p.lru[1:]
	kp := p.pools[evict]
	delete(p.pools, evict)
	if kp == nil {
		return
	}
	kp.mu.Lock()
	kp.live = false
	for _, e := range kp.free {
		e.sess.Destroy()
		noteIdleRemoved()
	}
	kp.free = nil
	kp.mu.Unlock()
}

// ---- fixed-shape recognizer pool (DLA / TSR / OCR-rec) ----

// sessKey is the pool key for the fixed-shape models. Unlike the DB detector
// these models always run at a constant input size, so the tuple is constant
// per modelDir in practice.
type sessKey struct {
	modelPath, inName, outName string
	inShape                    string
}

func sessKeyOf(modelPath, inName string, inShape []int64, outName string) sessKey {
	return sessKey{
		modelPath: modelPath,
		inName:    inName,
		outName:   outName,
		inShape:   shapeKey(inShape),
	}
}

func shapeKey(s []int64) string {
	parts := make([]string, len(s))
	for i, d := range s {
		parts[i] = strconv.FormatInt(d, 10)
	}
	return strings.Join(parts, ",")
}

// dlaSessions and tsrSessions are separate fixed-shape pools. DLA and TSR use
// different models and input sizes (layout.ort 1024x1024 vs tsr.ort 640x640),
// so they are distinct key-pools with independent idle caps. A single shared
// pool with one maxFree would give both the same cap, over-retaining one model
// and ignoring the other's calibrated quota.
var (
	dlaSessions = newSessionPool[sessKey, *session](0, 0)
	tsrSessions = newSessionPool[sessKey, *session](0, 0)
)

// getModelSession returns a reusable session from the given fixed-shape pool
// for the model signature plus a release func. The caller must call release
// exactly once. The pool is passed explicitly so each model's idle cap is
// independent.
func getModelSession(ctx context.Context, pool *sessionPool[sessKey, *session], modelPath, inName string, inShape []int64, outName string) (*session, func(), error) {
	key := sessKeyOf(modelPath, inName, inShape, outName)
	return pool.Get(ctx, key, func() (*session, error) {
		return NewSession(modelPath, inName, inShape, outName)
	})
}

// ---- dynamic-width OCR-rec pool ----

// recKey is the pool key for the OCR-rec model. With shape carried per Run
// via ModelInput, all input widths/batch sizes share one key; the inShape
// field retains the sentinel shape used at session creation.
type recKey struct {
	modelPath, inName, outName string
	inShape                    string
}

func recKeyOf(modelPath, inName string, inShape []int64, outName string) recKey {
	return recKey{
		modelPath: modelPath,
		inName:    inName,
		outName:   outName,
		inShape:   shapeKey(inShape),
	}
}

const (
	// recMaxShapePools bounds distinct key-pools. Since all rec shapes now share
	// one sentinel key, only one key-pool exists in practice; the bound is kept
	// as a guard against future key changes.
	recMaxShapePools = 96
	// recShapePoolCap caps idle sessions retained in the (now single-key) rec
	// pool; extras are Destroyed on release instead of pooled. All shapes share
	// one sentinel key, so this cap must cover typical concurrent Runs rather
	// than the old per-shape value of 1 (which only worked because capacity was
	// spread across up to 96 distinct shape keys).
	recShapePoolCap = 16
)

// recSessions is the dynamic-width OCR-rec pool. All input widths and batch
// sizes share one sentinel key, so it retains up to recShapePoolCap idle
// sessions at that key.
var recSessions = newSessionPool[recKey, *recSession](recMaxShapePools, recShapePoolCap)

// recSessionKeyShape is the sentinel shape used as the pool key and the
// weight-extraction hint. The underlying DynamicAdvancedSession is
// shape-agnostic; the caller supplies the real shape per Run via ModelInput,
// so all input widths/batch sizes share one pooled session per model.
var recSessionKeyShape = []int64{1, 3, 48, 640}

// getRecSession returns a reusable OCR-rec session plus a release func. The
// caller must call release exactly once. All input shapes share one pooled
// session key; the real shape is passed to Run via ModelInput.
func getRecSession(ctx context.Context, modelPath, inName, outName string) (*recSession, func(), error) {
	key := recKeyOf(modelPath, inName, recSessionKeyShape, outName)
	return recSessions.Get(ctx, key, func() (*recSession, error) {
		// Weight sharing is best-effort: a failure here degrades to a normal
		// (non-shared) session rather than breaking OCR-rec entirely.
		weights, werr := sharedWeights(modelPath, inName, recSessionKeyShape, outName)
		if werr != nil {
			log.Printf("deepdoc/native: rec weight sharing unavailable for %s: %v",
				modelPath, werr)
			weights = nil
		}
		return newRecSession(modelPath, inName, recSessionKeyShape, outName, weights)
	})
}
