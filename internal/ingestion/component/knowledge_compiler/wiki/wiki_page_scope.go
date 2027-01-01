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

package wiki

import (
	"fmt"
	"strings"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// wikiPageSelection decides which identities get a page in entity mode. The
// zero value selects every entity and concept.
type wikiPageSelection struct {
	scope common.WikiPageScope
	// entityTypes holds the slug form of the configured entity types, the same
	// form entityPageSlug embeds in a page slug.
	entityTypes map[string]struct{}
}

func newWikiPageSelection(cfg map[string]any) (wikiPageSelection, error) {
	scope, err := common.ParseWikiPageScope(cfg)
	if err != nil {
		return wikiPageSelection{}, err
	}
	selection := wikiPageSelection{scope: scope}
	if scope != common.WikiPageScopeConfiguredEntities {
		return selection, nil
	}
	selection.entityTypes = make(map[string]struct{})
	for _, raw := range wikiTemplateFields(cfg, "entity") {
		field, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		if entityType := entityTypeSlug(firstString(field["type"])); entityType != "" {
			selection.entityTypes[entityType] = struct{}{}
		}
	}
	if len(selection.entityTypes) == 0 {
		return wikiPageSelection{}, fmt.Errorf("wiki: %s %q requires at least one entity type", common.WikiPageScopeKey, scope)
	}
	return selection, nil
}

func (s wikiPageSelection) restricted() bool {
	return s.scope == common.WikiPageScopeEntities || s.scope == common.WikiPageScopeConfiguredEntities
}

func (s wikiPageSelection) allowsEntityType(entityType string) bool {
	return s.allowsEntityTypeSlug(entityTypeSlug(entityType))
}

func (s wikiPageSelection) allowsEntityTypeSlug(typeSlug string) bool {
	if s.scope != common.WikiPageScopeConfiguredEntities {
		return true
	}
	_, ok := s.entityTypes[typeSlug]
	return ok
}

// allowsCandidate reports whether a stored page may absorb a selected page.
// Pages compiled before the scope was narrowed stay in the dataset until their
// documents are compiled again, and updating one of them would bring an
// excluded page back.
func (s wikiPageSelection) allowsCandidate(candidate common.WikiPageCandidate) bool {
	if !s.restricted() {
		return true
	}
	rest, isEntity := strings.CutPrefix(strings.TrimSpace(candidate.Slug), "entity/")
	if !isEntity {
		return false
	}
	typeSlug, _, typed := strings.Cut(rest, "/")
	if !typed {
		typeSlug = ""
	}
	return s.allowsEntityTypeSlug(typeSlug)
}
