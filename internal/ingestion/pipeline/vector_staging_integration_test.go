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

//go:build integration

package pipeline

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/redis/go-redis/v9"

	"ragflow/internal/ingestion/component/schema"
	"ragflow/internal/ingestion/vectorstage"
	"ragflow/internal/tokenizer"
)

func TestVectorStagingGeneral(t *testing.T) {
	addr := os.Getenv("RAGFLOW_TEST_KVROCKS_ADDR")
	if addr == "" {
		t.Skip("set RAGFLOW_TEST_KVROCKS_ADDR for an isolated Kvrocks instance")
	}
	client := vectorstage.NewClient(&redis.Options{Addr: addr, Password: os.Getenv("RAGFLOW_TEST_KVROCKS_PASSWORD")})
	defer client.Close()
	if err := tokenizer.Init(&tokenizer.PoolConfig{MinSize: 1, MaxSize: 2}); err != nil {
		t.Fatal(err)
	}
	const name, text = "chain.txt", "Alpha paragraph.\n\nBeta paragraph."
	doc := seedTemplateDocument(t, withRealTemplateDeps(t), name, "test", name, text)
	dsl, err := LoadBuiltinDSL("general")
	if err != nil {
		t.Fatal(err)
	}
	tok := terminalComponentIDsFromTemplate(t, []byte(dsl))[0]
	run := func(t *testing.T, raw string, opts ...PipelineOption) any {
		t.Helper()
		pipe, err := NewPipelineFromDSL([]byte(raw), t.Name(), opts...)
		if err != nil {
			t.Fatal(err)
		}
		attachFixedEmbedderFactory(t, pipe)
		out, err := pipe.Run(t.Context(), map[string]any{"doc_id": doc, "kb_id": "test-kb"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		payload, err := ExtractPayload(raw, out)
		if err != nil {
			t.Fatal(err)
		}
		if (payload["embedding_token_consumption"] != nil) != (raw == dsl) {
			t.Fatal("wrong terminal payload")
		}
		rows, ok := schema.ChunkCarrierToMaps(terminalPayloadFromRunOutput(t, out, tok)["chunks"])
		if !ok || len(rows) != 1 {
			t.Fatalf("expected one tokenizer row, got %d", len(rows))
		}
		return rows[0]["q_4_vec"]
	}

	// Compare paths exactly on the same host: a separate calculation can
	// round differently when the architecture supports fused multiply-add.
	inline := floatSliceFromAny(t, run(t, dsl))
	if len(inline) != 4 || !approxFloat(inline[0], expectedFixedEmbedderFirst(name, text)) {
		t.Fatalf("unexpected baseline vector %v", inline)
	}
	t.Run("on", func(t *testing.T) {
		stage := vectorstage.New(client)
		defer stage.Cleanup(t.Context())
		vec := run(t, dsl, WithVectorSink(stage))
		loaded, err := stage.Load(t.Context(), 0, 1)
		if err != nil || vec != nil || len(loaded) != 1 || !slices.Equal(loaded[0], inline) {
			t.Fatalf("staged=%v inline=%v want=%v err=%v", loaded, vec, inline, err)
		}
	})

	t.Run("different-output", func(t *testing.T) {
		// The scheduler still runs the tokenizer via obj.downstream, but
		// ExtractPayload now reads its predecessor's output instead.
		root, err := UnwrapCanvasDSL([]byte(dsl))
		if err != nil {
			t.Fatal(err)
		}
		nodes := root["components"].(map[string]any)
		parentID := nodes[tok].(map[string]any)["upstream"].([]any)[0].(string)
		parent := nodes[parentID].(map[string]any)
		parent["obj"].(map[string]any)["downstream"] = parent["downstream"]
		delete(parent, "downstream")
		other, err := json.Marshal(root)
		if err != nil {
			t.Fatal(err)
		}

		stage := vectorstage.New(client)
		defer stage.Cleanup(t.Context())
		vec := run(t, string(other), WithVectorSink(stage))
		if stage.Rows() != 0 || !slices.Equal(floatSliceFromAny(t, vec), inline) {
			t.Fatalf("staged rows=%d inline=%v want=%v", stage.Rows(), vec, inline)
		}
	})
}
