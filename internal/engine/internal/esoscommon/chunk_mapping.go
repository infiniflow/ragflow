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

package esoscommon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"sync"

	"ragflow/internal/common"
	"ragflow/internal/engine/types"
	"ragflow/internal/utility"

	"go.uber.org/zap"
)

func chunkObjectProperties(keys []string) map[string]any {
	props := map[string]any{}
	for _, key := range keys {
		props[key] = map[string]any{"type": "object", "enabled": false}
	}
	return props
}

// IndexTemplate is the request body shared by Elasticsearch and OpenSearch.
type IndexTemplate struct {
	IndexPatterns []string       `json:"index_patterns"`
	Priority      int            `json:"priority"`
	Template      map[string]any `json:"template"`
}

// BuildIndexTemplate adds object columns only to the engine's chunk mapping.
func BuildIndexTemplate(name, pattern, file, chunkMapping string, priority ...int) (*IndexTemplate, error) {
	if name == "" || pattern == "" {
		return nil, fmt.Errorf("template name and index pattern cannot be empty")
	}
	if file == "" {
		file = chunkMapping
	}
	path, err := utility.FindConfFileInProject(file)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(*path)
	if err != nil {
		return nil, fmt.Errorf("failed to read mapping file %q: %w", *path, err)
	}
	var mapping map[string]any
	if err := json.Unmarshal(data, &mapping); err != nil {
		return nil, fmt.Errorf("failed to parse mapping file %q: %w", *path, err)
	}
	if file == chunkMapping {
		AddChunkObjectMappings(mapping)
	}
	body := &IndexTemplate{
		IndexPatterns: []string{pattern},
		Priority:      1,
		Template:      map[string]any{"settings": mapping["settings"], "mappings": mapping["mappings"]},
	}
	if len(priority) > 0 {
		body.Priority = priority[0]
	}
	return body, nil
}

// AddChunkObjectMappings keeps opaque data in _source without indexing its keys.
func AddChunkObjectMappings(mapping map[string]any) {
	mappings, _ := mapping["mappings"].(map[string]any)
	if props, ok := mappings["properties"].(map[string]any); ok {
		maps.Copy(props, chunkObjectProperties(types.ChunkObjectColumns()))
	}
}

// ChunkMappings remembers verified columns for one engine connection.
type ChunkMappings struct {
	indices sync.Map // index name -> *indexMapping
}

type indexMapping struct {
	mu    sync.Mutex
	ready bool
}

func (m *ChunkMappings) Forget(index string) { m.indices.Delete(index) }

// Ensure verifies all object columns together before the first object write.
func (m *ChunkMappings) Ensure(ctx context.Context, perform func(*http.Request) (*http.Response, error), index string) error {
	keys := types.ChunkObjectColumns()
	if len(keys) == 0 {
		return nil
	}
	value, _ := m.indices.LoadOrStore(index, &indexMapping{})
	state := value.(*indexMapping)
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.ready {
		return nil
	}

	path := "/" + url.PathEscape(index) + "/_mapping"
	current, err := readChunkMappings(ctx, perform, path)
	if err != nil {
		return err
	}
	missing := make([]string, 0, len(keys))
	for _, key := range keys {
		need := len(current) == 0
		for name, mapping := range current {
			field, ok := mapping.Mappings.Properties[key]
			if !ok {
				need = true
				continue
			}
			if (field.Type != "" && field.Type != "object") || field.Enabled == nil || *field.Enabled {
				return fmt.Errorf("incompatible mapping for %s.%s: expected object with enabled=false", name, key)
			}
		}
		if need {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		if err := putChunkObjects(ctx, perform, path, missing); err != nil {
			return err
		}
		common.Info("Added chunk object mappings", zap.String("index", index), zap.Strings("columns", missing))
	}
	// An alias can point at a different index on the next call.
	_, concrete := current[index]
	state.ready = concrete && len(current) == 1
	return nil
}

type chunkMapping struct {
	Mappings struct {
		Properties map[string]struct {
			Type    string
			Enabled *bool
		}
	}
}

func readChunkMappings(ctx context.Context, perform func(*http.Request) (*http.Response, error), path string) (map[string]chunkMapping, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path+"?filter_path=*.mappings.properties.*.type,*.mappings.properties.*.enabled,error.type", nil)
	if err != nil {
		return nil, err
	}
	resp, err := perform(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		var result struct{ Error struct{ Type string } }
		if resp.StatusCode == http.StatusNotFound && json.Unmarshal(body, &result) == nil && result.Error.Type == "index_not_found_exception" {
			return nil, fmt.Errorf("%w: %s", types.ErrIndexNotFound, path)
		}
		return nil, fmt.Errorf("GET %s: HTTP %d: %s", path, resp.StatusCode, body)
	}
	var current map[string]chunkMapping
	if err := json.NewDecoder(resp.Body).Decode(&current); err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	return current, nil
}

func putChunkObjects(ctx context.Context, perform func(*http.Request) (*http.Response, error), path string, keys []string) error {
	data, err := json.Marshal(map[string]any{"properties": chunkObjectProperties(keys)})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := perform(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return fmt.Errorf("PUT %s: HTTP %d: %s", path, resp.StatusCode, body)
	}
	_, err = io.Copy(io.Discard, resp.Body)
	return err
}
