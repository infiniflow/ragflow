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

package service

import (
	"fmt"
	"strings"
)

// confluenceSyncScope describes which Confluence pages a connector scans. It
// mirrors the connector's base page query: a custom cql_query replaces the
// index mode, and each index mode only uses its own selector.
type confluenceSyncScope struct {
	wikiBase  string
	isCloud   bool
	cqlQuery  string
	indexMode string
	selector  string
	recursive bool
}

func confluenceScopeString(value any) string {
	if value == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(value))
}

func confluenceScopeBool(value any, fallback bool) bool {
	switch typed := value.(type) {
	case nil:
		return fallback
	case bool:
		return typed
	case string:
		switch strings.ToLower(strings.TrimSpace(typed)) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	return fallback
}

func confluenceScopeOf(config map[string]any) confluenceSyncScope {
	scope := confluenceSyncScope{
		wikiBase:  strings.TrimRight(confluenceScopeString(config["wiki_base"]), "/"),
		isCloud:   confluenceScopeBool(config["is_cloud"], true),
		cqlQuery:  confluenceScopeString(config["cql_query"]),
		indexMode: strings.ToLower(confluenceScopeString(config["index_mode"])),
	}
	if scope.indexMode == "" {
		scope.indexMode = "everything"
	}
	if scope.cqlQuery != "" {
		scope.indexMode = ""
		return scope
	}
	switch scope.indexMode {
	case "space":
		scope.selector = confluenceScopeString(config["space"])
	case "page":
		scope.selector = confluenceScopeString(config["page_id"])
		scope.recursive = confluenceScopeBool(config["index_recursively"], false)
	}
	return scope
}

// confluenceSyncScopeChanged reports whether saving next over previous changes
// which Confluence pages the connector scans. Credential, batch size and other
// non-scope settings do not count.
func confluenceSyncScopeChanged(previous, next map[string]any) bool {
	if previous == nil || next == nil {
		return false
	}
	return confluenceScopeOf(previous) != confluenceScopeOf(next)
}
