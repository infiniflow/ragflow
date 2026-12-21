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

// Package prompts serves the embedded prompt templates (see templates.go) and
// the citation-rules text the final answer must follow.
package prompts

import (
	"fmt"
	"strings"
)

// citationIDSuffix is appended after rendering the citation prompt template:
// the examples in the template carry illustrative IDs, and without this
// caveat the model can emit them instead of the real chunk IDs it was given.
const citationIDSuffix = "\n\nIMPORTANT: The example IDs above (45, 46, 78, etc.) are illustrative only. Use the actual chunk IDs from the provided knowledge blocks." +
	" Cite each source INDIVIDUALLY as [ID:i][ID:j]; NEVER merge consecutive citations into a range such as [ID:i-j]."

// CitationPrompt returns the citation-rules text the final answer must follow.
// A non-empty user-defined override (citation_guidelines) replaces the embedded
// template, and citationIDSuffix is always appended in both cases so the
// illustrative-IDs caveat still applies.
func CitationPrompt(userDefined string) string {
	if strings.TrimSpace(userDefined) != "" {
		return userDefined + citationIDSuffix
	}
	data, err := templatesFS.ReadFile("citation_prompt.md")
	if err != nil {
		// The md is embedded in the binary; a load failure is a build/packaging
		// defect, not a runtime condition. Panic so it surfaces loudly in tests
		// rather than silently shipping empty citation rules.
		panic(fmt.Sprintf("internal/rag/prompts: citation_prompt.md: %v", err))
	}
	return strings.TrimSpace(string(data)) + citationIDSuffix
}
