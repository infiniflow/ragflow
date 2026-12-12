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
	"encoding/json"
	"fmt"
	"io"

	"github.com/elastic/go-elasticsearch/v8/esapi"

	"ragflow/internal/engine/metafilter"
)

// metaFieldKindResolver reports how the metadata indices typed the fields a
// filter reads, so that each clause can be built for its field instead of for
// its operand. decisive names the fields whose type decides the query: one of
// those read as absent from a cached mapping is read again before it counts.
func (e *Engine) metaFieldKindResolver(ctx context.Context, indexNames []string, decisive []string) (metafilter.FieldKindResolver, error) {
	return e.metaFieldKinds.Resolver(ctx, indexNames, e.indexMapping, decisive)
}

// indexMapping reads one index's mapping.
func (e *Engine) indexMapping(ctx context.Context, indexName string) (map[string]interface{}, error) {
	req := esapi.IndicesGetMappingRequest{Index: []string{indexName}}
	res, err := req.Do(ctx, e.client)
	defer closeESBody(res)
	if err != nil {
		return nil, fmt.Errorf("failed to get mapping of %s: %w", indexName, err)
	}
	if res.IsError() {
		bodyBytes, _ := io.ReadAll(res.Body)
		if reason := extractErrorReason(bodyBytes); reason != "" {
			return nil, fmt.Errorf("elasticsearch error getting mapping of %s: %s", indexName, reason)
		}
		return nil, fmt.Errorf("elasticsearch returned error getting mapping of %s: %s", indexName, res.Status())
	}

	var mappings map[string]interface{}
	if err := json.NewDecoder(res.Body).Decode(&mappings); err != nil {
		return nil, fmt.Errorf("failed to decode mapping of %s: %w", indexName, err)
	}
	return mappings, nil
}
