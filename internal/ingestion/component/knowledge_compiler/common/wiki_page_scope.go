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
)

// WikiPageScopeKey is the wiki template setting that selects which extracted
// identities get a page of their own in entity mode.
const WikiPageScopeKey = "page_scope"

// WikiPageScope is a value of WikiPageScopeKey. It limits pages only: every
// extracted entity, concept, claim and relation is still available as evidence.
type WikiPageScope string

const (
	// WikiPageScopeAll builds a page for every entity and concept.
	WikiPageScopeAll WikiPageScope = "all"
	// WikiPageScopeEntities builds entity pages and no concept pages.
	WikiPageScopeEntities WikiPageScope = "entities"
	// WikiPageScopeConfiguredEntities builds pages only for entities whose type
	// is listed in the template's entity specification.
	WikiPageScopeConfiguredEntities WikiPageScope = "configured_entities"
)

// ParseWikiPageScope reads the page scope of a wiki template config. An absent
// or empty value means WikiPageScopeAll.
func ParseWikiPageScope(cfg map[string]any) (WikiPageScope, error) {
	raw, ok := cfg[WikiPageScopeKey]
	if !ok || raw == nil {
		return WikiPageScopeAll, nil
	}
	value, isString := raw.(string)
	if !isString {
		return "", fmt.Errorf("wiki %s must be a string", WikiPageScopeKey)
	}
	switch scope := WikiPageScope(strings.ToLower(strings.TrimSpace(value))); scope {
	case "":
		return WikiPageScopeAll, nil
	case WikiPageScopeAll, WikiPageScopeEntities, WikiPageScopeConfiguredEntities:
		return scope, nil
	default:
		return "", fmt.Errorf("unsupported wiki %s %q (expected all, entities or configured_entities)", WikiPageScopeKey, value)
	}
}
