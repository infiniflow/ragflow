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

package engine

import (
	"context"
	"fmt"
	"sync"

	"ragflow/internal/server/config"
)

// ServiceProbe answers the status page's question "is this backend reachable,
// and what does it report?" for one document engine.
//
// Probes are registered by name from init() in the file that decides which
// backends the build links (backends_default.go), and only that file mentions a
// backend package. A build that leaves a backend out therefore leaves its client
// library out too: asking for the probe reports the backend as absent instead of
// keeping an HTTP client alive for a server it will never dial. That is how the
// desktop edition — which links only Infinity — answers for Elasticsearch.
type ServiceProbe func(ctx context.Context, cfg *config.Config) (map[string]interface{}, error)

var (
	probeMu sync.RWMutex
	probes  = map[string]ServiceProbe{}
)

// RegisterServiceProbe installs the probe for engineType. It is meant to run
// from init(), before any request can ask for one; the lock only guards the map
// against a registration that happens later than that.
func RegisterServiceProbe(engineType string, probe ServiceProbe) {
	probeMu.Lock()
	defer probeMu.Unlock()
	probes[engineType] = probe
}

// ProbeService runs the registered probe for engineType.
func ProbeService(ctx context.Context, engineType string, cfg *config.Config) (map[string]interface{}, error) {
	probeMu.RLock()
	probe, ok := probes[engineType]
	probeMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%s backend is not built into this edition", engineType)
	}
	return probe(ctx, cfg)
}
