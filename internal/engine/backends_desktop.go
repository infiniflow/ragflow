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

package engine

import (
	"context"
	"fmt"

	"ragflow/internal/engine/infinity"
	"ragflow/internal/server"
)

// newDocEngine builds the embedded Infinity engine, the only document backend the
// desktop build links: the process owns the data directory and serves it in
// place, so there is no external Elasticsearch, OpenSearch or SQL-dialect engine
// to connect to. Any other configured type is a configuration error rather than
// a fallback — silently degrading to a backend that is not compiled in would
// surface much later as missing search results.
func newDocEngine(ctx context.Context, engineType string) (DocEngine, error) {
	if engineType != string(EngineInfinity) {
		return nil, fmt.Errorf("%s doc engine is not built into the desktop edition", engineType)
	}
	return infinity.NewEngine(ctx, server.GetConfig().GetInfinityConfig())
}
