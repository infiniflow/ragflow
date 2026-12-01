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

package elasticsearch

import (
	"context"
	"errors"

	"ragflow/internal/server/config"
)

// ProbeClusterStats dials the configured cluster for a one-off stats read. The
// engine package registers it as the "elasticsearch" service probe, which keeps
// the client library out of builds that do not link this backend.
func ProbeClusterStats(ctx context.Context, cfg *config.Config) (map[string]interface{}, error) {
	if cfg == nil || !cfg.IsElasticConfigured() {
		return nil, errors.New("Elasticsearch configuration not found")
	}

	probe, err := NewEngine(ctx, cfg.GetElasticsearchConfig())
	if err != nil {
		return nil, err
	}
	defer probe.Close()

	return probe.GetClusterStats(ctx)
}
