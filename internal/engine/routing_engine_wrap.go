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

//go:build !desktop

package engine

import (
	"context"
	"fmt"

	"ragflow/internal/server"
	"ragflow/internal/server/config"
)

func wrapResourceGroupEngines(_ context.Context, primary DocEngine, engineType string) (DocEngine, error) {
	cfg := server.GetConfig()
	if cfg == nil {
		return primary, nil
	}
	groups := map[string]DocEngine{}
	for name, group := range cfg.GetResourceGroups() {
		if group.Elasticsearch == nil {
			continue
		}
		if engineType != string(EngineElasticsearch) {
			return nil, fmt.Errorf("resource_groups.%s.elasticsearch requires the elasticsearch doc engine", name)
		}
		groups[name] = newLazyElasticsearchEngine(name, config.ElasticsearchConfig{
			Hosts:    group.Elasticsearch.Hosts,
			Username: group.Elasticsearch.Username,
			Password: group.Elasticsearch.Password,
		})
	}
	routing := NewRoutingEngine(primary, groups, lookupDatasetResourceGroup)
	names := make([]string, 0, len(cfg.GetResourceGroups()))
	for name := range cfg.GetResourceGroups() {
		names = append(names, name)
	}
	routing.SetKnownGroups(names)
	routing.SetBatchLookup(lookupDatasetResourceGroups)
	setRoutingEngine(routing)
	return routing, nil
}
