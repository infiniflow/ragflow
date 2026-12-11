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

package esoscommon

import (
	"context"
	"sync"
	"time"

	"ragflow/internal/engine/metafilter"
)

// metaFieldKindsTTL is how long one index's field kinds are kept. Dynamic
// mapping adds a field when the first value is written to it, so a kind read
// before that write is missing rather than wrong, and a field that has just
// appeared is unknown for at most this long - which buys one round trip per
// index instead of one per search.
const metaFieldKindsTTL = 30 * time.Second

// MappingFetcher reads one index's mapping as the _mapping API returns it,
// keyed by index name.
type MappingFetcher func(ctx context.Context, indexName string) (map[string]interface{}, error)

// MetaFieldKinds answers how the metadata indices typed their fields, so that
// a filter clause can be built for the field it reads rather than for the
// operand it carries. Its zero value is ready to use.
type MetaFieldKinds struct {
	mu      sync.Mutex
	entries map[string]metaFieldKindsEntry
}

type metaFieldKindsEntry struct {
	kinds map[string]metafilter.FieldKind
	read  time.Time
}

// Resolver reports the kind of every field across indexNames.
//
// A field two indices type differently is unknown, because one query serves
// them all and a clause can only be right for one of them. An error means no
// resolver: the caller is expected to decline the push-down rather than query
// on a guess, since a clause the mapping refuses loses the whole request and a
// clause that silently matches nothing loses the documents.
func (k *MetaFieldKinds) Resolver(ctx context.Context, indexNames []string, fetch MappingFetcher) (metafilter.FieldKindResolver, error) {
	merged := make(map[string]metafilter.FieldKind)
	for i, indexName := range indexNames {
		kinds, err := k.kindsFor(ctx, indexName, fetch)
		if err != nil {
			return nil, err
		}
		for path, kind := range kinds {
			if i == 0 {
				merged[path] = kind
				continue
			}
			if seen, ok := merged[path]; !ok || seen != kind {
				merged[path] = metafilter.FieldKindUnknown
			}
		}
		if i > 0 {
			// A field the later index does not have at all is as unusable as
			// one it types differently.
			for path := range merged {
				if _, ok := kinds[path]; !ok {
					merged[path] = metafilter.FieldKindUnknown
				}
			}
		}
	}
	return func(fieldPath string) metafilter.FieldKind {
		return merged[fieldPath]
	}, nil
}

func (k *MetaFieldKinds) kindsFor(ctx context.Context, indexName string, fetch MappingFetcher) (map[string]metafilter.FieldKind, error) {
	k.mu.Lock()
	entry, cached := k.entries[indexName]
	k.mu.Unlock()
	if cached && time.Since(entry.read) < metaFieldKindsTTL {
		return entry.kinds, nil
	}

	response, err := fetch(ctx, indexName)
	if err != nil {
		return nil, err
	}
	kinds := ParseFieldKinds(response)

	k.mu.Lock()
	if k.entries == nil {
		k.entries = make(map[string]metaFieldKindsEntry)
	}
	k.entries[indexName] = metaFieldKindsEntry{kinds: kinds, read: time.Now()}
	k.mu.Unlock()
	return kinds, nil
}

// ParseFieldKinds reads the field kinds out of a _mapping response, keyed by
// dotted path. Multi-fields are left out: the `.keyword` sub-field is the
// clause builders' own fallback, and they do not need to be told it is there.
func ParseFieldKinds(response map[string]interface{}) map[string]metafilter.FieldKind {
	kinds := make(map[string]metafilter.FieldKind)
	for _, index := range response {
		indexMapping, ok := index.(map[string]interface{})
		if !ok {
			continue
		}
		mappings, ok := indexMapping["mappings"].(map[string]interface{})
		if !ok {
			continue
		}
		collectFieldKinds("", mappings, kinds)
	}
	return kinds
}

func collectFieldKinds(prefix string, node map[string]interface{}, kinds map[string]metafilter.FieldKind) {
	properties, ok := node["properties"].(map[string]interface{})
	if !ok {
		return
	}
	for name, raw := range properties {
		field, ok := raw.(map[string]interface{})
		if !ok {
			continue
		}
		path := name
		if prefix != "" {
			path = prefix + "." + name
		}
		if indexedType, ok := field["type"].(string); ok {
			kinds[path] = metafilter.KindForIndexedType(indexedType)
		}
		collectFieldKinds(path, field, kinds)
	}
}
