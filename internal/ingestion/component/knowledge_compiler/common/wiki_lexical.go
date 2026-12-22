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

package common

import (
	"fmt"
	"strings"

	"ragflow/internal/engine"
	"ragflow/internal/tokenizer"
)

// WikiPageUsesLexicalFields reports whether Wiki pages require pre-tokenized
// title and body columns for lexical search. Infinity analyzes its raw fields.
func WikiPageUsesLexicalFields(eng engine.DocEngine) bool {
	kind := engine.Type(eng)
	return kind == engine.EngineElasticsearch || kind == engine.EngineOpenSearch
}

// PopulateWikiPageLexicalFields derives the searchable fields from any title
// or Markdown body present in a full page write or partial page update.
// Return tokenization errors so the caller cannot persist a page with a stale
// or unsegmented lexical index.
func PopulateWikiPageLexicalFields(tok tokenizer.Tokenizer, fields map[string]interface{}) error {
	for _, names := range [][3]string{
		{"title_kwd", "title_tks", "title_sm_tks"},
		{"content_with_weight", "content_ltks", "content_sm_ltks"},
	} {
		text, ok := fields[names[0]].(string)
		if !ok {
			continue
		}
		coarse, fine, err := tokenizeWikiPageText(tok, text)
		if err != nil {
			return fmt.Errorf("tokenize wiki page %s: %w", names[0], err)
		}
		fields[names[1]], fields[names[2]] = coarse, fine
	}
	return nil
}

func tokenizeWikiPageText(tok tokenizer.Tokenizer, text string) (string, string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", "", nil
	}
	coarse, err := tok.Tokenize(text)
	if err != nil || coarse == "" {
		return coarse, "", err
	}
	fine, err := tok.FineGrainedTokenize(coarse)
	return coarse, fine, err
}
