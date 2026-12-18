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

package component

import (
	"context"
	"encoding/json"
	"errors"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
)

// toolErrorAsResultTool wraps an InvokableTool so that non-fatal tool errors
// are converted to tool-result messages the LLM can read, instead of aborting
// the ReAct loop. This restores the v0.27.x Python runtime behavior where a
// failed tool call (MCP isError, transport error, timeout) became a text
// result the model could reason about.
//
// The following errors are NOT converted and propagate as-is:
//   - context.Canceled (the run was interrupted)
//   - ctx.Err() != nil (parent context cancelled or deadline exceeded)
//   - compose.ExtractInterruptInfo hits (human-in-the-loop interrupts)
//
// The tool invocation recorder (wrapToolInvocationRecording) sits inside
// this wrapper, so it still sees and records the original error with
// status "error" before the error is converted to a result.
type toolErrorAsResultTool struct {
	einotool.InvokableTool
}

// InvokableRun delegates to the wrapped tool. If the tool returns an error
// that is not a cancellation or interrupt, the error is marshaled as a JSON
// payload with an _ERROR field so the LLM can see what went wrong and
// continue the conversation with the information it already has.
func (t *toolErrorAsResultTool) InvokableRun(ctx context.Context, argsJSON string, opts ...einotool.Option) (string, error) {
	result, err := t.InvokableTool.InvokableRun(ctx, argsJSON, opts...)
	if err == nil {
		return result, nil
	}
	// Propagate cancellation and deadline errors.
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return result, err
	}
	// Propagate human-in-the-loop interrupts.
	if _, ok := compose.ExtractInterruptInfo(err); ok {
		return result, err
	}
	// Convert all other tool errors to a result message for the LLM.
	payload, _ := json.Marshal(map[string]any{
		"_ERROR": err.Error(),
		"note":   "This tool call failed. Do not retry it in this turn; answer with the information you have.",
	})
	return string(payload), nil
}

// wrapToolErrorsAsResults wraps each invokable tool in tools with
// toolErrorAsResultTool so that tool errors become LLM-visible results
// instead of aborting the ReAct loop. Non-invokable tools are left as-is.
func wrapToolErrorsAsResults(tools []einotool.BaseTool) []einotool.BaseTool {
	wrapped := append([]einotool.BaseTool(nil), tools...)
	for i, base := range tools {
		invokable, ok := base.(einotool.InvokableTool)
		if !ok {
			continue
		}
		wrapped[i] = &toolErrorAsResultTool{InvokableTool: invokable}
	}
	return wrapped
}

