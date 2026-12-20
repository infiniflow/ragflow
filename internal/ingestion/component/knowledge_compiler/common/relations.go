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

import "strings"

// FilterOrphanRelations removes relation products whose endpoints are not
// present in the compilation result or the existing graph. Entity and relation rows are scoped
// by variant, template, and compile kind so unrelated templates cannot satisfy
// each other's endpoints.
func FilterOrphanRelations(products []Product, existing func(Product, string) bool) []Product {
	entities := make(map[string]struct{}, len(products))
	for _, product := range products {
		if product.Meta == nil || strings.TrimSpace(MetaString(product.Meta, "kind")) != "entity" {
			continue
		}
		name := normalizeRelationEndpoint(MetaString(product.Meta, "name"))
		if name != "" {
			entities[relationScope(product)+"\x00"+name] = struct{}{}
		}
	}

	hasEntity := func(product Product, name string) bool {
		_, ok := entities[relationScope(product)+"\x00"+name]
		return ok || (existing != nil && existing(product, name))
	}
	filtered := make([]Product, 0, len(products))
	for _, product := range products {
		from := normalizeRelationEndpoint(MetaString(product.Meta, "from"))
		to := normalizeRelationEndpoint(MetaString(product.Meta, "to"))
		isRelation := strings.TrimSpace(MetaString(product.Meta, "kind")) == "relation" || (from != "" || to != "")
		if isRelation && (from == "" || to == "" || !hasEntity(product, from) || !hasEntity(product, to)) {
			continue
		}
		filtered = append(filtered, product)
	}
	return filtered
}

func relationScope(product Product) string {
	compileKind := MetaString(product.Meta, "compile_kwd")
	if compileKind == "" {
		compileKind = string(product.Variant)
	}
	template := strings.TrimSpace(product.TemplateID)
	if template == "" {
		template = strings.TrimSpace(product.Kind)
	}
	return string(product.Variant) + "\x00" + template + "\x00" + compileKind
}

func normalizeRelationEndpoint(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), " "))
}

func MetaString(meta map[string]any, key string) string {
	value, _ := meta[key].(string)
	return value
}
