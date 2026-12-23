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

package core

import (
	"testing"

	"ragflow/internal/harness/core/schema"
)

func BenchmarkReActAgent_ReActLoop(b *testing.B) {
	tool := &mockTool{name: "bench_tool", desc: "benchmark tool"}
	ctx := b.Context()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		model := &mockModel{}
		model.addResp("tool")
		model.addResp("done")
		agent := NewReActAgent(&ReActConfig[*schema.Message]{
			Model:       model,
			Tools:       []Tool{tool},
			ToolsConfig: &ToolsNodeConfig{Tools: []Tool{tool}},
		})
		agent.name = "bench"
		iter := agent.Run(ctx, &AgentInput{Messages: []Message{schema.UserMessage("bench")}})
		for {
			_, ok := iter.Next()
			if !ok {
				break
			}
		}
	}
}

func BenchmarkReActAgent_NoTools(b *testing.B) {
	ctx := b.Context()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		model := &mockModel{}
		model.addResp("done")
		agent := NewReActAgent(&ReActConfig[*schema.Message]{Model: model})
		agent.name = "bench_nt"
		iter := agent.Run(ctx, &AgentInput{Messages: []Message{schema.UserMessage("hi")}})
		for {
			_, ok := iter.Next()
			if !ok {
				break
			}
		}
	}
}

func BenchmarkCancelContext_NewCancel(b *testing.B) {
	for i := 0; i < b.N; i++ {
		cc := newCancelContext()
		cc.triggerCancel(CancelImmediate)
	}
}
