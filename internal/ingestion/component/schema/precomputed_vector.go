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

package schema

const (
	// PrecomputedVectorModelKey carries the embedding model ID used by an
	// upstream component (such as KnowledgeCompiler) to compute a chunk's
	// q_<dim>_vec content vector. Transient pipeline metadata: consumed and
	// removed by Tokenizer (and defensively dropped before engine indexing).
	PrecomputedVectorModelKey = "_precomputed_vec_model"
	// PrecomputedVectorTextKey carries the exact input text passed to the
	// embedding model when producing a chunk's precomputed q_<dim>_vec vector.
	PrecomputedVectorTextKey = "_precomputed_vec_text"
)

// StripPrecomputedVectorProvenance deletes transient precomputed-vector
// provenance keys from a wire chunk map before engine persistence.
func StripPrecomputedVectorProvenance(row map[string]any) {
	if row == nil {
		return
	}
	delete(row, PrecomputedVectorModelKey)
	delete(row, PrecomputedVectorTextKey)
}

// StripChunkDocPrecomputedVectorProvenance deletes transient precomputed-vector
// provenance keys from a ChunkDoc's dynamic Fields map.
func StripChunkDocPrecomputedVectorProvenance(ck *ChunkDoc) {
	if ck == nil || ck.Fields == nil {
		return
	}
	delete(ck.Fields, PrecomputedVectorModelKey)
	delete(ck.Fields, PrecomputedVectorTextKey)
}
