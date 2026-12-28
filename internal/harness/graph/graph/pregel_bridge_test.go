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

package graph

// This import links the pregel engine into the graph/graph test binary.
// Without it, compiledGraph.Invoke() → "graph: pregel engine not installed"
// because PregelRunFunc is never registered in this isolated test binary.
// The pregel package's init() calls types.SetPregelRunFunc(runCompiledGraph),
// which is the function called by all compiled.Invoke() calls.
//
// This is the standard Go pattern for side-effect imports in tests.
// See also: stdlib database/sql tests import "database/sql/driver" drivers.
import _ "ragflow/internal/harness/graph/pregel"
