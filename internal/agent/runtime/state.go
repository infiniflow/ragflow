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

// runtime — per-run shared state for canvas components.
//
// CanvasState lives here (not in the canvas package) so that the
// builder-side (canvas) and the implementation-side (component) can
// both depend on it without forming an import cycle. The canvas
// package owns DSL types and topology building; the component package
// owns the registered component implementations; both read/write
// CanvasState through this package.
//
// Concurrency: a single sync.RWMutex guards every map in CanvasState.
// Helper methods (GetVar / SetVar / ReadVars / Snapshot / etc.) lock
// internally; callers should not access the exported map fields directly from
// concurrent run paths.
package runtime

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ragflow/internal/entity"

	"github.com/cloudwego/eino/compose"
)

// CanvasState is the per-run shared state bag that all components read/write
// through eino's StatePreHandler / StatePostHandler (compose/state.go).
//
// Field semantics:
//   - Outputs     : cpn_id -> param_name -> resolved value (variable source)
//   - Sys         : sys.* namespace (query, user_id, conversation_turns, files)
//   - Env         : env.* namespace (deployment-time constants)
//   - Path        : entry-point sequence (Begin nodes)
//   - History     : conversation history (chat-flow agents)
//   - Memory      : tool-call summaries kept separate from conversation turns
//   - Retrieval   : aggregate retrieval result (chunks, doc_aggs)
//   - Globals     : cross-canvas-instance globals
//   - CancelFlag  : set when cancel signal received; nodes may poll
//   - RunID       : unique per-run identifier (used by RunTracker + CheckPointStore)
type CanvasState struct {
	mu                 sync.RWMutex
	activeHistoryIndex int
	Outputs            map[string]map[string]any
	Sys                map[string]any
	Env                map[string]any
	Path               []string
	History            []map[string]any
	Memory             []map[string]any
	Retrieval          map[string]any
	Globals            map[string]any
	CancelFlag         *atomic.Bool
	RunID              string
	SessionID          string
}

// NewCanvasState returns a zero-valued CanvasState with all maps allocated.
// The atomic CancelFlag is allocated eagerly so nodes can safely poll it
// even before any cancel signal has been wired.
func NewCanvasState(runID, sessionID string) *CanvasState {
	s := &CanvasState{
		activeHistoryIndex: -1,
		Outputs:            make(map[string]map[string]any),
		Sys:                make(map[string]any),
		Env:                make(map[string]any),
		Path:               []string{},
		History:            []map[string]any{},
		Memory:             []map[string]any{},
		Retrieval:          make(map[string]any),
		Globals:            make(map[string]any),
		CancelFlag:         &atomic.Bool{},
		RunID:              runID,
		SessionID:          sessionID,
	}
	s.EnsureSysDate()
	return s
}

// EnsureSysDate fills sys.date with the current local timestamp when it
// is missing or blank, using the "YYYY-MM-DD HH:MM:SS" DSL wire format.
func (s *CanvasState) EnsureSysDate() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Sys == nil {
		s.Sys = make(map[string]any)
	}
	if v, ok := s.Sys["date"]; ok && strings.TrimSpace(fmt.Sprint(v)) != "" {
		return
	}
	s.Sys["date"] = time.Now().Format("2006-01-02 15:04:05")
}

// SeedIdentity writes the trusted caller identity into Sys. Both the normal
// run bootstrap (service layer) and the single-component debug endpoint
// (handler layer) call it so components depending on sys.user_id /
// sys.tenant_id — in particular the retrieval authorization check — see the
// same identity contract. Empty values are skipped so a missing caller
// tenant does not materialize an empty-string key. The caller owns the
// source of the values; request-supplied fields must never reach here.
func (s *CanvasState) SeedIdentity(userID, tenantID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Sys == nil {
		s.Sys = make(map[string]any)
	}
	if userID != "" {
		s.Sys["user_id"] = userID
	}
	if tenantID != "" {
		s.Sys["tenant_id"] = tenantID
	}
}

// init registers CanvasState with eino's internal type registry so
// that eino's StatePre/Post handler chain (which uses its own
// InternalSerializer, NOT stdlib encoding/json) recognises the
// type during the deepCopyState call that fires on every interrupt
// boundary. eino's serialization registry requires the type to
// implement both json.Marshaler AND json.Unmarshaler; CanvasState
// has both (below). Without this init, the interrupt path surfaces
// "failed to marshal state: unknown type: runtime.CanvasState"
// and the resume cycle is blocked at the eino layer.
func init() {
	_ = compose.RegisterSerializableType[CanvasState]("runtime.CanvasState")
}

// canvasStateJSON is the wire shape used by MarshalJSON / UnmarshalJSON.
// Defined so the field tags and omitempty semantics are pinned in one
// place. The CancelFlag is round-tripped as a bool (atomic.Bool can't
// be marshalled directly without a wrapper).
type canvasStateJSON struct {
	ActiveHistoryIndex *int                      `json:"active_history_index,omitempty"`
	Outputs            map[string]map[string]any `json:"outputs"`
	Sys                map[string]any            `json:"sys,omitempty"`
	Env                map[string]any            `json:"env,omitempty"`
	Path               []string                  `json:"path,omitempty"`
	History            []map[string]any          `json:"history,omitempty"`
	Memory             []map[string]any          `json:"memory,omitempty"`
	Retrieval          map[string]any            `json:"retrieval,omitempty"`
	Globals            map[string]any            `json:"globals,omitempty"`
	CancelFlag         bool                      `json:"cancel_flag"`
	RunID              string                    `json:"run_id"`
	SessionID          string                    `json:"session_id"`
}

// MarshalJSON serialises the CanvasState for eino's StatePre/Post
// handler chain (which JSON-encodes the state on every node boundary
// when a StateSerializer is wired) and for Kvrocks-backed CheckPointStore
// payloads.
//
// Eino's interrupt path hit "failed to marshal state: unknown
// type: runtime.CanvasState"
// because the struct had no MarshalJSON and contained a sync.RWMutex
// (unexported) + atomic.Bool (indirected; serialises as 8 bytes
// without explicit handling). This hook defines the stable wire shape
// (canvasStateJSON) and serialises through it.
//
// Concurrency: the lock is held briefly while we snapshot the maps;
// readers may briefly block during marshal, which is fine for the
// checkpoint/serializer hot path. The lock is read-only so concurrent
// SetVar calls also proceed.
func (s *CanvasState) MarshalJSON() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var activeHistoryIndex *int
	if s.activeHistoryIndex >= 0 {
		index := s.activeHistoryIndex
		activeHistoryIndex = &index
	}
	snap := canvasStateJSON{
		ActiveHistoryIndex: activeHistoryIndex,
		Outputs:            s.Outputs,
		Sys:                s.Sys,
		Env:                s.Env,
		Path:               s.Path,
		History:            s.History,
		Memory:             s.Memory,
		Retrieval:          s.Retrieval,
		Globals:            s.Globals,
		CancelFlag:         s.CancelFlag != nil && s.CancelFlag.Load(),
		RunID:              s.RunID,
		SessionID:          s.SessionID,
	}
	// Use SafeJSONMarshal to handle non-serializable values (funcs,
	// channels) that may have leaked into state maps.
	return SafeJSONMarshal(snap)
}

// UnmarshalJSON restores the wire shape produced by MarshalJSON.
// Cancels the read-lock contention: an unmarshal only happens during
// checkpoint restore (rare) and boot, so we accept the lock-acquire
// cost. atomic.Bool is allocated so the loaded value lands on a real
// pointer (nodes may poll it concurrently with unmarshal completion).
func (s *CanvasState) UnmarshalJSON(b []byte) error {
	var snap canvasStateJSON
	if err := UnmarshalCheckpointJSON(b, &snap); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Outputs = snap.Outputs
	s.Sys = snap.Sys
	s.Env = snap.Env
	s.Path = snap.Path
	s.History = snap.History
	s.activeHistoryIndex = -1
	if snap.ActiveHistoryIndex != nil {
		s.activeHistoryIndex = *snap.ActiveHistoryIndex
	}
	s.Memory = snap.Memory
	s.Retrieval = snap.Retrieval
	s.Globals = snap.Globals
	s.ensureInitializedLocked()
	s.CancelFlag.Store(snap.CancelFlag)
	s.RunID = snap.RunID
	s.SessionID = snap.SessionID
	return nil
}

// GetVar resolves a variable reference to its current value.
//
// Supported forms:
//
//	"cpn_id@param"        — Outputs[cpn_id][param]
//	"cpn_id@param.path"   — dot-path traversal on Outputs[cpn_id][param]
//	"sys.x"               — Sys["x"]   (also "sys.x.path")
//	"env.x"               — Env["x"]   (also "env.x.path")
//	"item"                — iteration alias (nil if unset)
//	"index"               — iteration alias (nil if unset)
//
// An unknown cpn_id returns (nil, nil) so callers can treat it as a literal
// fallback when appropriate.
func (s *CanvasState) GetVar(ref string) (any, error) {
	if ref == "" {
		return nil, fmt.Errorf("canvas: empty variable reference")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return getVarLocked(s, ref)
}

// SetVar writes Outputs[cpnID][param] = v. Nested keys separated by "." are
// auto-created. The lock is held for the entire walk to keep
// "walk + assign" atomic under concurrent writers.
func (s *CanvasState) SetVar(cpnID, param string, v any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()
	setVarLocked(s.Outputs, cpnID, param, v)
}

// ReadVars resolves a list of {{...}} references against the current state
// and returns them keyed by the original ref string. Intended for parameter
// binding: a component declares its input parameter references once, this
// resolves them in one locked pass.
//
// Empty / unresolvable refs map to nil (caller decides on nil-handling).
// The first error is returned and short-circuits the rest, but partial
// results are NOT used by callers — discard on err.
func (s *CanvasState) ReadVars(refs []string) (map[string]any, error) {
	out := make(map[string]any, len(refs))
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, ref := range refs {
		v, err := getVarLocked(s, ref)
		if err != nil {
			return nil, err
		}
		out[ref] = v
	}
	return out, nil
}

// Snapshot returns a shallow copy of each component's outputs for
// StatePreHandler. Nested values are shared and should be treated as
// read-only. SetVar copies the maps along a nested write path.
func (s *CanvasState) Snapshot() map[string]map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]map[string]any, len(s.Outputs))
	for k, v := range s.Outputs {
		cp := make(map[string]any, len(v))
		for kk, vv := range v {
			cp[kk] = vv
		}
		out[k] = cp
	}
	return out
}

// SnapshotNamespaces returns shallow copies of the non-Outputs state
// namespaces that components may read/write directly via GetVar /
// writeVar, namely sys.*, env.*, and the iteration/global aliases.
func (s *CanvasState) SnapshotNamespaces() (sys map[string]any, env map[string]any, globals map[string]any) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	sys = make(map[string]any, len(s.Sys))
	for k, v := range s.Sys {
		sys[k] = v
	}
	env = make(map[string]any, len(s.Env))
	for k, v := range s.Env {
		env[k] = v
	}
	globals = make(map[string]any, len(s.Globals))
	for k, v := range s.Globals {
		globals[k] = v
	}
	return sys, env, globals
}

// MergeNamespaces adds the supplied values to the three shared namespaces.
// Existing keys are preserved unless replaced by an incoming value.
func (s *CanvasState) MergeNamespaces(sys, env, globals map[string]any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()
	maps.Copy(s.Sys, sys)
	maps.Copy(s.Env, env)
	maps.Copy(s.Globals, globals)
}

// ReplaceNamespaces replaces the three shared namespaces with defensive
// copies of the supplied maps.
func (s *CanvasState) ReplaceNamespaces(sys, env, globals map[string]any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Sys = maps.Clone(sys)
	if s.Sys == nil {
		s.Sys = make(map[string]any)
	}
	s.Env = maps.Clone(env)
	if s.Env == nil {
		s.Env = make(map[string]any)
	}
	s.Globals = maps.Clone(globals)
	if s.Globals == nil {
		s.Globals = make(map[string]any)
	}
}

// SetHistory replaces the conversation history with a defensive copy.
func (s *CanvasState) SetHistory(history []map[string]any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.History = cloneMapSlice(history)
	s.activeHistoryIndex = -1
}

// AppendHistory adds one user or assistant turn. payload preserves the
// Python DSL value while content is the text consumed by Go LLM components.
func (s *CanvasState) AppendHistory(role string, payload any) {
	if s == nil || role == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appendHistory(role, payload)
	s.activeHistoryIndex = -1
}

// AppendCurrentUser adds the user prompt for the in-flight turn and records
// its exact history index. SnapshotPriorHistory uses this identity instead of
// guessing that any trailing user entry must be the current prompt.
func (s *CanvasState) AppendCurrentUser(payload any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.activeHistoryIndex = s.appendHistory("user", payload)
}

func (s *CanvasState) appendHistory(role string, payload any) int {
	payload = cloneJSONValue(payload)
	s.History = append(s.History, map[string]any{
		"role":    role,
		"content": historyContent(payload),
		"payload": payload,
	})
	return len(s.History) - 1
}

// SnapshotHistory returns a defensive copy of all conversation turns.
func (s *CanvasState) SnapshotHistory() []map[string]any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneMapSlice(s.History)
}

// SnapshotPriorHistory returns completed turns before the current in-flight
// user input. Python appends the current user before workflow execution but
// excludes it when prepending history to the same LLM request.
func (s *CanvasState) SnapshotPriorHistory() []map[string]any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	history := cloneMapSlice(s.History)
	if s.activeHistoryIndex >= 0 && s.activeHistoryIndex == len(history)-1 {
		return history[:s.activeHistoryIndex]
	}
	return history
}

// SetMemory replaces tool-call memory with a defensive copy.
func (s *CanvasState) SetMemory(memory []map[string]any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Memory = cloneMapSlice(memory)
}

// AppendMemory records one tool-call summary without polluting conversation
// history used by message-history windows.
func (s *CanvasState) AppendMemory(user, assistant, summary string) {
	if s == nil || summary == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Memory = append(s.Memory, map[string]any{
		"user":      user,
		"assistant": assistant,
		"summary":   summary,
	})
}

// SnapshotMemory returns a defensive copy of tool-call memory.
func (s *CanvasState) SnapshotMemory() []map[string]any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneMapSlice(s.Memory)
}

// AppendSysHistory appends a rendered entry to sys.history while accepting
// both []any and []string values decoded from existing DSLs.
func (s *CanvasState) AppendSysHistory(entry string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Sys == nil {
		s.Sys = make(map[string]any)
	}
	var history []any
	switch value := s.Sys["history"].(type) {
	case []any:
		history = append(history, value...)
	case []string:
		history = make([]any, 0, len(value)+1)
		for _, item := range value {
			history = append(history, item)
		}
	}
	s.Sys["history"] = append(history, entry)
}

// SetSysHistory replaces sys.history with a defensive copy.
func (s *CanvasState) SetSysHistory(history []any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Sys == nil {
		s.Sys = make(map[string]any)
	}
	s.Sys["history"] = append([]any(nil), history...)
}

// SnapshotSysHistory returns sys.history in its canonical []any wire shape.
func (s *CanvasState) SnapshotSysHistory() []any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	switch value := s.Sys["history"].(type) {
	case []any:
		return append([]any(nil), value...)
	case []string:
		out := make([]any, 0, len(value))
		for _, item := range value {
			out = append(out, item)
		}
		return out
	default:
		return []any{}
	}
}

// IncrementConversationTurns advances sys.conversation_turns once for the
// current run. JSON-backed DSLs commonly decode numbers as float64, while
// tests and programmatic callers often use int, so preserve either shape.
func (s *CanvasState) IncrementConversationTurns() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Sys == nil {
		s.Sys = make(map[string]any)
	}
	switch turns := s.Sys["conversation_turns"].(type) {
	case int:
		s.Sys["conversation_turns"] = turns + 1
	case int32:
		s.Sys["conversation_turns"] = turns + 1
	case int64:
		s.Sys["conversation_turns"] = turns + 1
	case float32:
		s.Sys["conversation_turns"] = turns + 1
	case float64:
		s.Sys["conversation_turns"] = turns + 1
	default:
		s.Sys["conversation_turns"] = 1
	}
}

func cloneMapSlice(items []map[string]any) []map[string]any {
	if items == nil {
		return nil
	}
	if len(items) == 0 {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, cloneJSONValue(item).(map[string]any))
	}
	return out
}

func cloneJSONValue(value any) any {
	return cloneJSONReflect(reflect.ValueOf(value))
}

func cloneJSONReflect(value reflect.Value) any {
	if !value.IsValid() {
		return nil
	}
	switch value.Kind() {
	case reflect.Interface, reflect.Pointer:
		if value.IsNil() {
			return nil
		}
		return cloneJSONReflect(value.Elem())
	case reflect.Map:
		if value.IsNil() {
			return map[string]any(nil)
		}
		copyItem := make(map[string]any, value.Len())
		iter := value.MapRange()
		for iter.Next() {
			copyItem[fmt.Sprint(iter.Key().Interface())] = cloneJSONReflect(iter.Value())
		}
		return copyItem
	case reflect.Slice:
		if value.IsNil() {
			return []any(nil)
		}
		fallthrough
	case reflect.Array:
		copyItem := make([]any, value.Len())
		for index := range value.Len() {
			copyItem[index] = cloneJSONReflect(value.Index(index))
		}
		return copyItem
	case reflect.Struct:
		raw, err := json.Marshal(value.Interface())
		if err != nil {
			return value.Interface()
		}
		var copyItem any
		if err := json.Unmarshal(raw, &copyItem); err != nil {
			return value.Interface()
		}
		return copyItem
	default:
		return value.Interface()
	}
}

func historyContent(payload any) string {
	switch value := payload.(type) {
	case nil:
		return ""
	case string:
		return value
	case map[string]any:
		if content, ok := value["content"].(string); ok {
			return content
		}
		return ""
	default:
		return fmt.Sprint(value)
	}
}

// RecordOutput stores payload under Outputs[cpnID][bucket]. Used by the
// StatePostHandler to persist a node's result so downstream nodes can
// resolve {{cpnID@bucket.x}} references against it.
func (s *CanvasState) RecordOutput(cpnID, bucket string, payload any) {
	if cpnID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureInitializedLocked()
	b, ok := s.Outputs[cpnID]
	if !ok || b == nil {
		b = make(map[string]any)
		s.Outputs[cpnID] = b
	}
	b[bucket] = payload
}

func (s *CanvasState) ensureInitializedLocked() {
	if s.Outputs == nil {
		s.Outputs = make(map[string]map[string]any)
	}
	if s.Sys == nil {
		s.Sys = make(map[string]any)
	}
	if s.Env == nil {
		s.Env = make(map[string]any)
	}
	if s.Retrieval == nil {
		s.Retrieval = make(map[string]any)
	}
	if s.Globals == nil {
		s.Globals = make(map[string]any)
	}
	if s.CancelFlag == nil {
		s.CancelFlag = &atomic.Bool{}
	}
}

// GetGlobal returns a value from the workflow-wide Globals bag. Globals is a
// generic, cross-component scratch space owned by CanvasState; the set of
// keys an ingestion pipeline elects to store there is ingestion-specific and
// therefore lives in the ingestion component package, not here.
func (s *CanvasState) GetGlobal(key string) (any, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.Globals[key]
	return v, ok
}

// SetGlobal writes a value into the workflow-wide Globals bag. It is the
// single, lock-safe mutation point for Globals so callers never touch the map
// field directly.
func (s *CanvasState) SetGlobal(key string, val any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Globals == nil {
		s.Globals = make(map[string]any)
	}
	s.Globals[key] = val
}

// GetSys reads a value from the sys namespace.
func (s *CanvasState) GetSys(key string) (any, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.Sys[key]
	return value, ok
}

// GetSysString reads a string value from the sys namespace.
func (s *CanvasState) GetSysString(key string) (string, bool) {
	value, ok := s.GetSys(key)
	if !ok {
		return "", false
	}
	text, ok := value.(string)
	return text, ok
}

// SetSys writes a value into the sys namespace.
func (s *CanvasState) SetSys(key string, value any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Sys == nil {
		s.Sys = make(map[string]any)
	}
	s.Sys[key] = value
}

// GetEnv reads a value from the env namespace.
func (s *CanvasState) GetEnv(key string) (any, bool) {
	if s == nil {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.Env[key]
	return value, ok
}

// SetEnv writes a value into the env namespace.
func (s *CanvasState) SetEnv(key string, value any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Env == nil {
		s.Env = make(map[string]any)
	}
	s.Env[key] = value
}

// snapshotRetrieval copies the containers that reference merges update.
// Individual chunk and document rows are immutable once published.
func (s *CanvasState) snapshotRetrieval() map[string]any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.Retrieval) == 0 {
		return nil
	}
	snapshot := maps.Clone(s.Retrieval)
	if chunks, ok := snapshot["chunks"].([]any); ok {
		snapshot["chunks"] = slices.Clone(chunks)
	}
	if docs, ok := snapshot["doc_aggs"].(map[string]any); ok {
		snapshot["doc_aggs"] = maps.Clone(docs)
	}
	if excerpts, ok := snapshot["agentic_search_excerpts"]; ok {
		snapshot["agentic_search_excerpts"] = cloneJSONValue(excerpts)
	}
	return snapshot
}

// SaveRetrieval snapshots the request's references for the workflow checkpoint.
func (s *CanvasState) SaveRetrieval(request *CanvasState) {
	snapshot := request.snapshotRetrieval()
	if snapshot == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Retrieval = snapshot
}

// RestoreRetrieval seeds a fresh request. Later node pre-handlers must
// preserve references already added by other nodes in this request.
func (s *CanvasState) RestoreRetrieval(checkpoint *CanvasState) {
	s.mu.RLock()
	empty := len(s.Retrieval) == 0
	s.mu.RUnlock()
	if !empty {
		return
	}
	snapshot := checkpoint.snapshotRetrieval()
	if snapshot == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.Retrieval) == 0 {
		s.Retrieval = snapshot
	}
}

// GetRetrievalChunks returns a snapshot of the chunks recorded in
// state.Retrieval["chunks"]. The Retrieval map is the canvas-level
// aggregate that the Retrieval tool populates during the ReAct loop;
// the post-stream citation-grounding call reads it back to
// build the prompts.CitationSource list.
//
// The function returns nil when the state has no chunks recorded
// (a non-retrieval canvas, or no tool call has populated the field
// yet). The returned slice is a fresh copy so callers can range
// over it without holding the lock.
func (s *CanvasState) GetRetrievalChunks() []map[string]any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, ok := s.Retrieval["chunks"]
	if !ok {
		return nil
	}
	list, ok := raw.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, m)
	}
	return out
}

// GetRetrievalReference returns the run-level reference payload consumed by
// the agent chat stream (message_end.reference shape, with doc_aggs as a
// list for the frontend).
func (s *CanvasState) GetRetrievalReference() map[string]any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.Retrieval) == 0 {
		return nil
	}

	chunks := copyRetrievalList(s.Retrieval["chunks"])
	docAggs := copyRetrievalDocAggs(s.Retrieval["doc_aggs"])
	if len(chunks) == 0 && len(docAggs) == 0 {
		return nil
	}
	return map[string]any{
		"chunks":   chunks,
		"doc_aggs": docAggs,
		"total":    len(chunks),
	}
}

func copyRetrievalList(value any) []any {
	switch list := value.(type) {
	case []any:
		out := make([]any, len(list))
		copy(out, list)
		return out
	case []map[string]any:
		out := make([]any, 0, len(list))
		for _, item := range list {
			out = append(out, item)
		}
		return out
	default:
		return nil
	}
}

func copyRetrievalDocAggs(value any) []any {
	switch aggs := value.(type) {
	case []any:
		out := make([]any, len(aggs))
		copy(out, aggs)
		return out
	case []map[string]any:
		out := make([]any, 0, len(aggs))
		for _, item := range aggs {
			out = append(out, item)
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(aggs))
		for key := range aggs {
			keys = append(keys, key)
		}
		// Sort by document name to keep the payload stable across runs. The
		// document id breaks ties between sources that share a title.
		sort.SliceStable(keys, func(i, j int) bool {
			aggI, _ := aggs[keys[i]].(map[string]any)
			aggJ, _ := aggs[keys[j]].(map[string]any)
			nameI, _ := aggI["doc_name"].(string)
			nameJ, _ := aggJ["doc_name"].(string)
			if nameI != nameJ {
				return nameI < nameJ
			}
			idI, _ := aggI["doc_id"].(string)
			idJ, _ := aggJ["doc_id"].(string)
			if idI != idJ {
				return idI < idJ
			}
			return keys[i] < keys[j]
		})
		out := make([]any, 0, len(keys))
		for _, key := range keys {
			out = append(out, aggs[key])
		}
		return out
	default:
		return nil
	}
}

// SetRetrievalChunks records the supplied chunks into
// state.Retrieval["chunks"]. Existing entries are replaced
// (last-writer-wins) so a multi-tool canvas reflects the most
// recent retrieval pass when the Agent's grounding call reads the
// state.
func (s *CanvasState) SetRetrievalChunks(chunks []map[string]any) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Retrieval == nil {
		s.Retrieval = make(map[string]any)
	}
	asAny := make([]any, 0, len(chunks))
	for _, c := range chunks {
		asAny = append(asAny, c)
	}
	s.Retrieval["chunks"] = asAny
	delete(s.Retrieval, "agentic_search_excerpts")
}

// SaveParallelRetrieval keeps the exported node's own hits across item
// interrupts. The aggregate can already contain another excerpt of the same ID.
func (s *CanvasState) SaveParallelRetrieval(id string, chunks, docs []map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	byNode, _ := s.Retrieval["parallel_outputs"].(map[string]any)
	if byNode == nil {
		byNode = make(map[string]any)
		s.Retrieval["parallel_outputs"] = byNode
	}
	byNode[id] = map[string]any{"chunks": copyRetrievalList(chunks), "doc_aggs": copyRetrievalList(docs)}
}

// CaptureParallelRetrievalOutputs snapshots only the fields selected for export
// before downstream components can reassign them.
func (s *CanvasState) CaptureParallelRetrievalOutputs(export *ParallelRetrievalExport, outputs map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	byNode, _ := s.Retrieval["parallel_outputs"].(map[string]any)
	source, _ := byNode[export.ID].(map[string]any)
	if source == nil {
		return
	}
	original := make(map[string]any, len(export.Fields))
	for _, field := range export.Fields {
		original[field] = cloneJSONValue(outputs[field])
	}
	source["original"] = original
}

// ParallelRetrievals returns sources in node ID order when at least one
// complete export still matches the original retrieval.
func (s *CanvasState) ParallelRetrievals(item map[string]any) []any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	byNode, _ := s.Retrieval["parallel_outputs"].(map[string]any)
	var refs []any
	for _, id := range slices.Sorted(maps.Keys(byNode)) {
		source := byNode[id].(map[string]any)
		original, _ := source["original"].(map[string]any)
		outputs, _ := item[id].(map[string]any)
		for field, value := range original {
			if reflect.DeepEqual(outputs[field], value) {
				refs = append(refs, map[string]any{"chunks": source["chunks"], "doc_aggs": source["doc_aggs"]})
				break
			}
		}
	}
	return refs
}

// SetRetrievalReferences records the chunks and document aggregates emitted by
// a canvas search component.
func (s *CanvasState) SetRetrievalReferences(chunks, docAggs []map[string]any) {
	s.setRetrievalReferences(chunks, docAggs, nil)
}

// SetAgenticSearchReferences retains distinct excerpts when successive
// keyword searches return different passages under the same chunk ID.
func (s *CanvasState) SetAgenticSearchReferences(chunks, docAggs []map[string]any, excerpts map[string][]string) {
	s.setRetrievalReferences(chunks, docAggs, excerpts)
}

func (s *CanvasState) setRetrievalReferences(chunks, docAggs []map[string]any, excerpts map[string][]string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Retrieval == nil {
		s.Retrieval = make(map[string]any)
	}
	chunkValues, _ := s.Retrieval["chunks"].([]any)
	if chunkValues == nil {
		chunkValues = make([]any, 0, len(chunks))
	}
	// Normally both indices identify the same row. A pre-existing snapshot
	// may contain duplicates: image references belong to the first match,
	// while AgenticSearch updates the last match for its stored excerpts.
	type positions struct{ first, last int }
	seenChunkIDs := make(map[string]positions, len(chunkValues)+len(chunks))
	for i, value := range chunkValues {
		chunk, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if id, ok := retrievalReferenceID(chunk); ok {
			pos, found := seenChunkIDs[id]
			if !found {
				pos.first = i
			}
			pos.last = i
			seenChunkIDs[id] = pos
		}
	}
	// Excerpts can contain newlines or be prefixes of one another. Keep
	// their boundaries across checkpoints, outside the chat references.
	published, _ := s.Retrieval["agentic_search_excerpts"].(map[string]any)
	if excerpts != nil && published == nil {
		published = make(map[string]any)
		s.Retrieval["agentic_search_excerpts"] = published
	}
	for _, chunk := range chunks {
		if excerpts != nil {
			id, _ := chunk["chunk_id"].(string)
			if pos, found := seenChunkIDs[id]; !found {
				parts := make([]any, 0, len(excerpts[id]))
				for _, excerpt := range excerpts[id] {
					parts = append(parts, excerpt)
				}
				published[id] = parts
			} else if parts, owned := published[id].([]any); owned {
				existing := chunkValues[pos.last].(map[string]any)
				chunkValues[pos.last], published[id] = mergeSearchExcerpts(existing, parts, excerpts[id])
			}
		}
		if id, ok := retrievalReferenceID(chunk); ok {
			if pos, exists := seenChunkIDs[id]; exists {
				existing := chunkValues[pos.first].(map[string]any)
				chunkValues[pos.first] = mergeRetrievalImageReferences(existing, chunk)
				continue
			}
			seenChunkIDs[id] = positions{first: len(chunkValues), last: len(chunkValues)}
		}
		chunkValues = append(chunkValues, chunk)
	}

	docAggValues, _ := s.Retrieval["doc_aggs"].(map[string]any)
	if docAggValues == nil {
		docAggValues = make(map[string]any, len(docAggs))
	}
	seenDocAggKeys := make(map[string]struct{}, len(docAggValues)+len(docAggs))
	for _, item := range docAggValues {
		existing, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if key, ok := retrievalDocAggKey(existing); ok {
			seenDocAggKeys[key] = struct{}{}
		}
	}
	for _, docAgg := range docAggs {
		key, ok := retrievalDocAggKey(docAgg)
		if !ok {
			continue
		}
		// Retain the first aggregate per document id. Aggregates without an
		// id fall back to the document name, matching the previous behavior.
		// Keying by id keeps two sources with the same title but different
		// URLs from collapsing into one doc_agg. Existing entries are re-keyed
		// from their fields so checkpoints written before this change also
		// dedupe correctly.
		if _, exists := seenDocAggKeys[key]; exists {
			continue
		}
		seenDocAggKeys[key] = struct{}{}
		docAggValues[key] = docAgg
	}
	s.Retrieval["chunks"] = chunkValues
	s.Retrieval["doc_aggs"] = docAggValues
}

func mergeSearchExcerpts(existing map[string]any, parts []any, excerpts []string) (map[string]any, []any) {
	old, _ := existing["content"].(string)
	text := old
	for _, excerpt := range excerpts {
		if !slices.Contains(parts, any(excerpt)) {
			parts = append(parts, excerpt)
			text += "\n" + excerpt
		}
	}
	if text == old {
		return existing, parts
	}
	updated := maps.Clone(existing)
	updated["content"], updated["content_with_weight"] = text, text
	return updated, parts
}

func mergeRetrievalImageReferences(dst, src map[string]any) map[string]any {
	incoming := entity.DecodeChunkImageRefs(src)
	if len(incoming) == 0 {
		return dst
	}
	// Earlier retrieval snapshots still share the original chunk map.
	updated := maps.Clone(dst)
	updated[entity.ChunkImageRefsKey] = MergeImageRefs(entity.DecodeChunkImageRefs(dst), incoming)
	return updated
}

// MergeImageRefs updates merged in place, keeping first-seen image order
// and the best positive rank for each image across retrievals.
func MergeImageRefs(merged, incoming []entity.ChunkImageRef) []entity.ChunkImageRef {
	positions := make(map[string]int, len(merged))
	for i, ref := range merged {
		positions[ref.ImageID] = i
	}
	for _, ref := range incoming {
		if i, ok := positions[ref.ImageID]; ok {
			if ref.MatchRank > 0 && (merged[i].MatchRank == 0 || ref.MatchRank < merged[i].MatchRank) {
				merged[i].MatchRank = ref.MatchRank
			}
			continue
		}
		positions[ref.ImageID] = len(merged)
		merged = append(merged, ref)
	}
	return merged
}

func retrievalReferenceID(chunk map[string]any) (string, bool) {
	value, ok := chunk["id"]
	if !ok || value == nil {
		return "", false
	}
	id := fmt.Sprint(value)
	return id, id != ""
}

// retrievalDocAggKey returns the dedupe key for a document aggregate.
// Documents with an id are keyed by that id so same-title sources from
// different URLs stay distinct. Aggregates without an id fall back to the
// document name. Empty document names are skipped, matching the previous
// behavior.
func retrievalDocAggKey(docAgg map[string]any) (string, bool) {
	docName, _ := docAgg["doc_name"].(string)
	if docName == "" {
		return "", false
	}
	if docID, _ := docAgg["doc_id"].(string); docID != "" {
		return "id:" + docID, true
	}
	return "name:" + docName, true
}

// GetRetrievalDocAggs returns a shallow snapshot keyed by document id when
// present, otherwise by document name.
func (s *CanvasState) GetRetrievalDocAggs() map[string]map[string]any {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	raw, _ := s.Retrieval["doc_aggs"].(map[string]any)
	if raw == nil {
		return nil
	}
	out := make(map[string]map[string]any, len(raw))
	for _, item := range raw {
		agg, ok := item.(map[string]any)
		if !ok {
			continue
		}
		key, _ := agg["doc_id"].(string)
		if key == "" {
			key, _ = agg["doc_name"].(string)
		}
		if key == "" {
			continue
		}
		out[key] = agg
	}
	return out
}

// getVarLocked is the lock-free inner GetVar. Caller must hold s.mu (read or
// write) for the entire call.
func getVarLocked(s *CanvasState, ref string) (any, error) {
	switch {
	case ref == "item":
		return s.Globals["__item__"], nil
	case ref == "index":
		return s.Globals["__index__"], nil
	case strings.HasPrefix(ref, "sys."):
		return ValueAtPath(s.Sys, strings.TrimPrefix(ref, "sys.")), nil
	case strings.HasPrefix(ref, "env."):
		return ValueAtPath(s.Env, strings.TrimPrefix(ref, "env.")), nil
	case strings.Contains(ref, "@"):
		idx := strings.Index(ref, "@")
		cpnID, tail := ref[:idx], ref[idx+1:]
		outputs, ok := s.Outputs[cpnID]
		if !ok {
			return nil, nil
		}
		return ValueAtPath(outputs, tail), nil
	default:
		return nil, fmt.Errorf("agent: invalid variable reference %q", ref)
	}
}

// setVarLocked is the lock-free inner SetVar. Caller must hold s.mu.
func setVarLocked(outputs map[string]map[string]any, cpnID, param string, v any) {
	bucket, ok := outputs[cpnID]
	if !ok || bucket == nil {
		bucket = make(map[string]any)
		outputs[cpnID] = bucket
	}
	parts := strings.Split(param, ".")
	cur := bucket
	for i, p := range parts {
		if i == len(parts)-1 {
			cur[p] = v
			return
		}
		next, _ := cur[p].(map[string]any)
		if next == nil {
			next = make(map[string]any)
		} else {
			// Other outputs and earlier snapshots may still share this map.
			next = maps.Clone(next)
		}
		cur[p] = next
		cur = next
	}
}

// ValueAtPath walks a dot-path inside a generic Go value. The path is split
// on "." and dispatched by intermediate type in order:
//
//  1. nil  → return nil
//  2. string → try json.Unmarshal, then continue on the parsed value
//  3. map[string]any → index by key
//  4. generic or object list → index by int (cast failure → nil)
//  5. else → return nil
//
// The empty path returns the root value as-is.
func ValueAtPath(root any, path string) any {
	if path == "" {
		return root
	}
	parts := strings.Split(path, ".")
	cur := root
	for _, p := range parts {
		cur = step(cur, p)
		if cur == nil {
			return nil
		}
	}
	return cur
}

func step(cur any, key string) any {
	switch v := cur.(type) {
	case nil:
		return nil
	case map[string]any:
		return v[key]
	case string:
		// Strings can be JSON-encoded dicts/lists; try once.
		var parsed any
		if err := json.Unmarshal([]byte(v), &parsed); err == nil {
			return step(parsed, key)
		}
		return nil
	case []any:
		return listPathValue(v, key)
	case []map[string]any:
		return listPathValue(v, key)
	default:
		return nil
	}
}

func listPathValue[T any](list []T, key string) any {
	idx, err := strconv.Atoi(key)
	if err != nil || idx < 0 || idx >= len(list) {
		return nil
	}
	return list[idx]
}
