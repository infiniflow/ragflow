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

package tool

import (
	"fmt"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/tokenizer"
)

func formatSearchReferenceBlock(chunk map[string]any, content string) string {
	return strings.Join([]string{
		"\nID: " + searchReferenceText(chunk["id"]),
		"├── Title: " + strings.Join(strings.Fields(searchReferenceText(chunk["document_name"])), " "),
		"├── URL: " + searchReferenceText(chunk["url"]),
		"└── Content:\n" + content,
	}, "\n")
}

// renderSearchReferences formats reference chunks for a prompt and stops once
// the content passes 97% of maxTokens. A maxTokens of 0 or less means no limit.
func renderSearchReferences(chunks []map[string]any, maxTokens int) string {
	usedTokens := 0
	blocks := make([]string, 0, len(chunks))
	for _, chunk := range chunks {
		content := searchReferenceText(chunk["content"])
		usedTokens += tokenizer.NumTokensFromString(content)
		blocks = append(blocks, formatSearchReferenceBlock(chunk, content))
		if maxTokens > 0 && float64(maxTokens)*0.97 < float64(usedTokens) {
			break
		}
	}
	return strings.Join(blocks, "\n")
}

func searchReferenceText(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return strings.TrimSpace(text)
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

func firstSearchReferenceText(record map[string]any, keys []string) string {
	for _, key := range keys {
		if text := searchReferenceText(record[key]); text != "" {
			return text
		}
	}
	return ""
}

// labeledSearchText puts a label in front of a value; a blank value stays blank.
func labeledSearchText(label, value string) string {
	if value == "" {
		return ""
	}
	return label + value
}

func nonEmptySearchTexts(values ...string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v != "" {
			out = append(out, v)
		}
	}
	return out
}

// searchReference is what a citation is made of.
type searchReference struct{ title, url, content string }

// buildReferenceChunks turns references into citation chunks and document
// aggregates, dropping those without content.
func buildReferenceChunks(references []searchReference) ([]map[string]any, []map[string]any) {
	chunks := make([]map[string]any, 0, len(references))
	docAggs := make([]map[string]any, 0, len(references))
	for _, ref := range references {
		if ref.content == "" {
			continue
		}
		docID, dispID := referenceIDs(ref.url, ref.content)
		chunk := map[string]any{"id": dispID, "chunk_id": docID, "content": ref.content, "doc_id": docID, "document_id": docID}
		chunk["docnm_kwd"] = ref.title
		chunk["document_name"] = ref.title
		chunk["similarity"] = 1
		chunk["score"] = 1
		chunk["url"] = ref.url
		chunks = append(chunks, chunk)
		docAggs = append(docAggs, map[string]any{"doc_name": ref.title, "doc_id": docID, "count": 1, "url": ref.url})
	}
	return chunks, docAggs
}

// buildSearchReferenceChunks converts search result maps in envelope["results"]
// into citation chunks and document aggregates, dropping entries whose content
// fields are blank.
func buildSearchReferenceChunks(envelope map[string]any, contentKeys, urlKeys []string) ([]map[string]any, []map[string]any) {
	items := envelopeSlice(envelope, "results")
	references := make([]searchReference, 0, len(items))
	for _, raw := range items {
		record, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		text := strings.Join(strings.Fields(firstSearchReferenceText(record, contentKeys)), " ")
		references = append(references, searchReference{
			title:   searchReferenceText(record["title"]),
			url:     firstSearchReferenceText(record, urlKeys),
			content: common.TruncateRunes(text, 10000),
		})
	}
	return buildReferenceChunks(references)
}

func buildSearchComponentOutputs(envelope map[string]any, contentKeys, urlKeys []string, maxTokens int) map[string]any {
	chunks, _ := buildSearchReferenceChunks(envelope, contentKeys, urlKeys)
	return map[string]any{
		"formalized_content": renderSearchReferences(chunks, maxTokens),
		"json":               envelopeSlice(envelope, "results"),
	}
}
