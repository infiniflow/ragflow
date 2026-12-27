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

	appcommon "ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/tokenizer"
)

// WikiPageUsesLexicalFields reports whether Wiki pages require pre-tokenized
// title and body columns for lexical search. Infinity analyzes its raw fields.
func WikiPageUsesLexicalFields(eng engine.DocEngine) bool {
	kind := engine.Type(eng)
	return kind == engine.EngineElasticsearch || kind == engine.EngineOpenSearch
}

var wikiPageLexicalColumns = [...]struct{ raw, coarse, fine string }{
	{"title_kwd", "title_tks", "title_sm_tks"},
	{"content_with_weight", "content_ltks", "content_sm_ltks"},
}

// WikiPageLexicalSources selects changed text and stored text whose lexical
// fields are missing. An unchanged title or body is only a tokenizer input;
// it must not be added to the partial update itself.
func WikiPageLexicalSources(fields, existing map[string]interface{}) map[string]string {
	sources := make(map[string]string, len(wikiPageLexicalColumns))
	for _, column := range wikiPageLexicalColumns {
		value, found := fields[column.raw]
		if !found {
			if existing[column.coarse] != nil && existing[column.fine] != nil {
				continue
			}
			value, found = existing[column.raw]
		}
		if found {
			sources[column.raw] = appcommon.FirstEngineString(value)
		}
	}
	return sources
}

// PopulateWikiPageLexicalFields writes the derived columns for the selected
// title or body. Tokenization errors prevent an incomplete lexical write.
func PopulateWikiPageLexicalFields(tok tokenizer.Tokenizer, fields map[string]interface{}, sources map[string]string) error {
	for _, column := range wikiPageLexicalColumns {
		text, ok := sources[column.raw]
		if !ok {
			continue
		}
		coarse, fine, err := tokenizeWikiPageText(tok, text)
		if err != nil {
			return fmt.Errorf("tokenize wiki page %s: %w", column.raw, err)
		}
		fields[column.coarse], fields[column.fine] = coarse, fine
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
