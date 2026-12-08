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

package models

import "strings"

// extractThinkContent splits inline reasoning out of a completion. It returns
// (nil, content) when the content carries no closing </think> tag.
//
// Reasoning models served through a chat template (DeepSeek-R1 and its
// distills, QwQ, ...) often end the generation prompt with "<think>\n", so the
// completion starts inside the reasoning block and only the closing tag comes
// back. Everything before that closing tag is reasoning too; requiring the
// opening tag left the whole chain of thought, plus a stray "</think>", in the
// answer.
func extractThinkContent(content *string) (*string, *string) {
	if content == nil {
		return nil, nil
	}

	startTag := "<think>"
	endTag := "</think>"

	endIdx := strings.Index(*content, endTag)
	if endIdx == -1 {
		return nil, content
	}

	thinking := (*content)[:endIdx]
	if startIdx := strings.Index(thinking, startTag); startIdx != -1 {
		thinking = thinking[startIdx+len(startTag):]
	}
	answer := (*content)[endIdx+len(endTag):]

	thinking = strings.TrimLeft(thinking, "\n")
	answer = strings.TrimLeft(answer, "\n")

	return &thinking, &answer
}
