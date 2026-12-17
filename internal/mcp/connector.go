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

package mcp

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"ragflow/internal/tokenizer"
)

// ServiceConnector implements the Connector interface using in-process
// service layer calls, avoiding HTTP round-trips to self.
type ServiceConnector struct {
	listDatasets func(ctx context.Context, page, pageSize int) ([]map[string]interface{}, int64, error)
	listChats    func(ctx context.Context, page, pageSize int, orderby string, desc bool) ([]map[string]interface{}, int64, error)
	retrieval    func(ctx context.Context, req RetrievalRequest) (*RetrievalOutput, error)
}

// NewServiceConnector creates a ServiceConnector.
// The function arguments abstract the service dependencies so this package
// does not import the service layer directly.
func NewServiceConnector(
	listDatasetsFunc func(ctx context.Context, page, pageSize int) ([]map[string]interface{}, int64, error),
	listChatsFunc func(ctx context.Context, page, pageSize int, orderby string, desc bool) ([]map[string]interface{}, int64, error),
	retrievalFunc func(ctx context.Context, req RetrievalRequest) (*RetrievalOutput, error),
) *ServiceConnector {
	return &ServiceConnector{
		listDatasets: listDatasetsFunc,
		listChats:    listChatsFunc,
		retrieval:    retrievalFunc,
	}
}

func (c *ServiceConnector) ListDatasets(ctx context.Context, page, pageSize int) (string, error) {
	data, _, err := c.listDatasets(ctx, page, min(pageSize, 100))
	if err != nil {
		return "", err
	}
	return listText(data, false)
}

func (c *ServiceConnector) ListChats(ctx context.Context, page, pageSize int, orderby string, desc bool) (string, error) {
	data, _, err := c.listChats(ctx, page, pageSize, orderby, desc)
	if err != nil {
		return "", err
	}
	return listText(data, true)
}

func listText(data []map[string]any, chats bool) (string, error) {
	lines := make([]string, 0, len(data))
	for _, d := range data {
		description, ok := d["description"]
		if chats && !ok {
			description = ""
		}
		item := map[string]any{"id": d["id"], "name": d["name"], "description": description}
		b, err := json.Marshal(item)
		if err != nil {
			return "", err
		}
		lines = append(lines, string(b))
	}
	return strings.Join(lines, "\n"), nil
}

func (c *ServiceConnector) Retrieval(ctx context.Context, req RetrievalRequest) (*RetrievalOutput, error) {
	if req.RerankID == "" && req.VectorSimilarityWeight < 1 {
		terms, err := evidenceTerms(req.Question)
		if err != nil {
			return nil, err
		}
		req.EvidenceTerms = terms
	}
	return c.retrieval(ctx, req)
}

// evidenceTerms returns the question's analyzer tokens together with its
// unstemmed words. Elasticsearch/OpenSearch index stemmed tokens in
// content_ltks and title_tks; Infinity stores the raw text in those same
// fields, so carrying both forms keeps evidence matching consistent across
// backends without stemming the passages.
func evidenceTerms(question string) ([]string, error) {
	if question == "" {
		return nil, nil
	}
	tokens, err := tokenizer.Analyze(question)
	if err != nil {
		return nil, err
	}
	var terms []string
	// Leave room for unstemmed words even on long questions: the analyzer
	// pass stops at eight tokens and the raw pass fills up to ten terms.
	add := func(text string, cap int) bool {
		term := strings.ToLower(strings.TrimSpace(text))
		switch term {
		case "制度", "标准", "规定", "公司", "员工", "请问", "帮我", "请帮", "请帮我", "一下", "查询", "查找", "帮忙", "请教", "please", "find", "show", "me",
			"多少", "有哪些", "介绍", "怎么办", "相关", "问题", "怎么做", "如何", "怎么", "什么", "哪些", "怎样", "是否", "可以", "需要", "the", "how", "what", "where", "can", "and", "for", "are", "with", "does", "from", "to", "is", "do", "my", "of", "in", "on":
			return false
		}
		if len(terms) >= cap || utf8.RuneCountInString(term) < 2 || !strings.ContainsFunc(term, unicode.IsLetter) || slices.Contains(terms, term) {
			return len(terms) >= cap
		}
		terms = append(terms, term)
		return len(terms) >= cap
	}
	for _, tok := range tokens {
		if add(tok.Text, 8) {
			break
		}
	}
	// Analyze stems English words (company -> compani). Raw words recover the
	// unstemmed forms; CJK questions stay a single raw word here, with their
	// segmented vocabulary already covered by the analyzer tokens above.
	for _, word := range strings.FieldsFunc(question, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if add(word, 10) {
			break
		}
	}
	return terms, nil
}
