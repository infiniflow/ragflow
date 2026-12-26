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

package core

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"ragflow/internal/harness/core/schema"
)

// FailoverConfig configures model failover behavior.
type FailoverConfig[M MessageType] struct {
	// Models contains backup models tried in order after the primary.
	Models []Model[M]
	// ShouldFailover is called to decide whether to try the next model.
	ShouldFailover func(ctx context.Context, err error) bool
	// GetFailoverModel is called to dynamically select a failover model.
	// If BindTools was called on the failover wrapper, it is also applied to the
	// returned model before Generate or Stream. Implementations that reuse a
	// model instance across calls must synchronize BindTools with Generate and
	// Stream (and re-bind each run's intended tool set to avoid carryover), or
	// return a fresh model per call.
	GetFailoverModel func(ctx context.Context, err error) Model[M]
}

type FailoverConfigMsg = FailoverConfig[*schema.Message]

// failoverModel provides failover across multiple chat models.
type failoverModel[M MessageType] struct {
	models           []Model[M]
	shouldFailover   func(ctx context.Context, err error) bool
	getFailoverModel func(ctx context.Context, err error) Model[M]

	mu            sync.RWMutex
	boundTools    []*schema.ToolInfo
	hasBoundTools bool
}

func newFailoverModel[M MessageType](models []Model[M], cfg *FailoverConfig[M]) Model[M] {
	var sf func(ctx context.Context, err error) bool
	var gf func(ctx context.Context, err error) Model[M]
	if cfg != nil {
		sf = cfg.ShouldFailover
		gf = cfg.GetFailoverModel
	}
	return &failoverModel[M]{
		models:           models,
		shouldFailover:   sf,
		getFailoverModel: gf,
	}
}

func (m *failoverModel[M]) selectFailoverModel(ctx context.Context, lastErr error, static Model[M]) (Model[M], bool, error) {
	if m.shouldFailover != nil && !m.shouldFailover(ctx, lastErr) {
		return nil, true, fmt.Errorf("failover skipped: %w", lastErr)
	}
	if m.getFailoverModel != nil {
		if dynamic := m.getFailoverModel(ctx, lastErr); dynamic != nil {
			m.mu.RLock()
			hasBoundTools := m.hasBoundTools
			var tools []*schema.ToolInfo
			if hasBoundTools {
				tools = append([]*schema.ToolInfo(nil), m.boundTools...)
			}
			m.mu.RUnlock()
			if hasBoundTools {
				if err := dynamic.BindTools(tools); err != nil {
					return nil, false, fmt.Errorf("bind tools on failover model: %w", err)
				}
			}
			return dynamic, false, nil
		}
	}
	return static, false, nil
}

func (m *failoverModel[M]) Generate(ctx context.Context, input []M, opts ...ModelOption) (M, error) {
	var zero M
	if len(m.models) == 0 {
		return zero, fmt.Errorf("no models configured for failover")
	}
	var lastErr error
	for i, model := range m.models {
		if i > 0 {
			selected, stop, err := m.selectFailoverModel(ctx, lastErr, model)
			if stop {
				return zero, err
			}
			if err != nil {
				lastErr = fmt.Errorf("model[%d]: %w (previous: %w)", i, err, lastErr)
				continue
			}
			model = selected
		}
		r, err := model.Generate(ctx, input, opts...)
		if err == nil {
			return r, nil
		}
		if errors.Is(err, ErrStreamCanceled) {
			return zero, err
		}
		lastErr = fmt.Errorf("model[%d]: %w", i, err)
	}
	if len(m.models) == 1 && m.getFailoverModel != nil {
		selected, stop, err := m.selectFailoverModel(ctx, lastErr, nil)
		if stop {
			return zero, err
		}
		if err != nil {
			lastErr = fmt.Errorf("failover model: %w (previous: %w)", err, lastErr)
			return zero, fmt.Errorf("all %d models failed: %w", len(m.models)+1, lastErr)
		}
		if selected != nil {
			r, err := selected.Generate(ctx, input, opts...)
			if err == nil {
				return r, nil
			}
			lastErr = fmt.Errorf("failover model: %w", err)
			return zero, fmt.Errorf("all %d models failed: %w", len(m.models)+1, lastErr)
		}
	}
	return zero, fmt.Errorf("all %d models failed: %w", len(m.models), lastErr)
}

func (m *failoverModel[M]) Stream(ctx context.Context, input []M, opts ...ModelOption) (*schema.StreamReader[M], error) {
	if len(m.models) == 0 {
		return nil, fmt.Errorf("no models configured for failover")
	}
	var lastErr error
	for i, model := range m.models {
		if i > 0 {
			selected, stop, err := m.selectFailoverModel(ctx, lastErr, model)
			if stop {
				return nil, err
			}
			if err != nil {
				lastErr = fmt.Errorf("model[%d]: %w (previous: %w)", i, err, lastErr)
				continue
			}
			model = selected
		}
		s, err := model.Stream(ctx, input, opts...)
		if err == nil {
			return s, nil
		}
		if errors.Is(err, ErrStreamCanceled) {
			return nil, err
		}
		lastErr = fmt.Errorf("model[%d]: %w", i, err)
	}
	if len(m.models) == 1 && m.getFailoverModel != nil {
		selected, stop, err := m.selectFailoverModel(ctx, lastErr, nil)
		if stop {
			return nil, err
		}
		if err != nil {
			lastErr = fmt.Errorf("failover model: %w (previous: %w)", err, lastErr)
			return nil, fmt.Errorf("all %d models failed to stream: %w", len(m.models)+1, lastErr)
		}
		if selected != nil {
			s, err := selected.Stream(ctx, input, opts...)
			if err == nil {
				return s, nil
			}
			lastErr = fmt.Errorf("failover model: %w", err)
			return nil, fmt.Errorf("all %d models failed to stream: %w", len(m.models)+1, lastErr)
		}
	}
	return nil, fmt.Errorf("all %d models failed to stream: %w", len(m.models), lastErr)
}

func (m *failoverModel[M]) BindTools(tools []*schema.ToolInfo) error {
	for _, model := range m.models {
		if err := model.BindTools(tools); err != nil {
			return err
		}
	}
	m.mu.Lock()
	m.boundTools = append([]*schema.ToolInfo(nil), tools...)
	m.hasBoundTools = true
	m.mu.Unlock()
	return nil
}

// WithModelFailover creates a failover-wrapped model.
func WithModelFailover[M MessageType](primary Model[M], secondaries ...Model[M]) Model[M] {
	all := append([]Model[M]{primary}, secondaries...)
	return newFailoverModel(all, nil)
}
