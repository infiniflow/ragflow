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

// Package core_test setup: import pregel to trigger pregel.init() which sets
// graph.PregelRunFunc, ensuring compiled.Invoke() uses the Pregel execution
// engine instead of the (now removed) sequential inline fallback.
package core

import _ "ragflow/internal/harness/graph/pregel"
