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

package agentic_rag

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"ragflow/internal/entity/models"
)

// retrievalModel forces the knowledge-layer tool when the caller says the answer
// must not be prepared without it. It derives progress from this turn's real tool
// call/result pairs, so prior conversation turns and incomplete calls cannot
// satisfy the requirement.
//
// It no longer forces the corpus or web tools: the model selects those itself
// (see TestRunDispatchesModelSelectedRetrievalTools), and a corpus run without a
// corpus search tool is rejected before the loop starts. The one case that still
// needs forcing is the knowledge layer in the direct-answer mode, where there is
// no corpus to read and a model could answer from its own weights instead of the
// prefetched assertions.
type retrievalModel struct {
	model.ToolCallingChatModel
	requiredTools []string
}

// modelForTools wraps the chat model so each name in extraRequired is called at
// least once before the answer is allowed.
//
// extraRequired names tools the caller needs called for a reason the corpus rule
// cannot express — the knowledge layer in the direct-answer mode. A name that is
// not in the tool set is ignored rather than forced: forcing a tool the model
// cannot call would hang the loop on an impossible choice.
func modelForTools(ctx context.Context, chatModel *models.EinoChatModel, tools []tool.BaseTool, extraRequired ...string) (model.ToolCallingChatModel, error) {
	names := make(map[string]bool, len(tools))
	for _, t := range tools {
		info, err := t.Info(ctx)
		if err != nil {
			return nil, fmt.Errorf("agentic_rag: ontology tool info: %w", err)
		}
		if info != nil {
			names[info.Name] = true
		}
	}
	var required []string
	for _, name := range extraRequired {
		if names[name] {
			required = append(required, name)
		}
	}
	if len(required) == 0 {
		return chatModel, nil
	}
	return &retrievalModel{ToolCallingChatModel: chatModel, requiredTools: required}, nil
}

func (m *retrievalModel) optionsFor(messages []*schema.Message, opts []model.Option) []model.Option {
	start := len(messages)
	for start > 0 {
		start--
		if messages[start] != nil && (messages[start].Role == schema.User || messages[start].Role == "") {
			break
		}
	}
	calls := make(map[string]string)
	completed := make(map[string]bool)
	for _, message := range messages[start:] {
		if message == nil {
			continue
		}
		if message.Role == schema.Assistant {
			for _, call := range message.ToolCalls {
				calls[call.ID] = call.Function.Name
			}
		}
		if message.Role == schema.Tool && calls[message.ToolCallID] != "" {
			completed[calls[message.ToolCallID]] = true
		}
	}
	choice := model.WithToolChoice(schema.ToolChoiceAllowed)
	for _, name := range m.requiredTools {
		if !completed[name] {
			choice = model.WithToolChoice(schema.ToolChoiceForced, name)
			break
		}
	}
	options := make([]model.Option, 0, len(opts)+1)
	options = append(options, opts...)
	return append(options, choice)
}

func (m *retrievalModel) Generate(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	return m.ToolCallingChatModel.Generate(ctx, messages, m.optionsFor(messages, opts)...)
}

func (m *retrievalModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	return m.ToolCallingChatModel.Stream(ctx, messages, m.optionsFor(messages, opts)...)
}

func (m *retrievalModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	bound, err := m.ToolCallingChatModel.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &retrievalModel{ToolCallingChatModel: bound, requiredTools: m.requiredTools}, nil
}
