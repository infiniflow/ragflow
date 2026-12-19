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
// A field two indices type differently is unknown: one query serves them all
// and a clause can only be right for one. A field no index maps at all is
// absent, which is an answer rather than an absence of one - no document holds
// a value for it. The two are not interchangeable: a clause for an unknown
// field is a guess the caller must decline, while a clause for an absent field
// correctly matches nothing.
//
// verifyAbsent names the fields whose answer decides the query. One of those
// missing from a cached index's mapping is read again before it is believed,
// because dynamic mapping adds a field when its first value is written and the
// cache would otherwise call a field that has just appeared absent for as long
// as its entry lives. The question is asked of each index on its own: a field
// another index maps is still new to this one, and merging first would hide
// that behind the type its neighbour reported.
//
// An error means no resolver. The caller then builds with none, and the
// conditions whose answer depends on a type decline on their own.
func (k *MetaFieldKinds) Resolver(ctx context.Context, indexNames []string, fetch MappingFetcher, verifyAbsent []string) (metafilter.FieldKindResolver, error) {
	merged, cachedAbsence, err := k.mergedKinds(ctx, indexNames, fetch, verifyAbsent, false)
	if err != nil {
		return nil, err
	}
	if cachedAbsence {
		merged, _, err = k.mergedKinds(ctx, indexNames, fetch, verifyAbsent, true)
		if err != nil {
			return nil, err
		}
	}
	return func(fieldPath string) metafilter.FieldKind {
		if kind, ok := merged[fieldPath]; ok {
			return kind
		}
		return metafilter.FieldKindAbsent
	}, nil
}

// anyAbsent reports whether any of the paths is missing from the mapping.
func anyAbsent(merged map[string]metafilter.FieldKind, paths []string) bool {
	for _, path := range paths {
		if _, ok := merged[path]; !ok {
			return true
		}
	}
	return false
}

// mergedKinds reads every index and keeps, per field, the one type they agree
// on. A field some indices do not have is not a disagreement: a clause on a
// field an index does not map simply matches nothing there. It also reports
// whether a cached index was missing one of the fields whose answer decides
// the query, which is the one absence worth a second read.
func (k *MetaFieldKinds) mergedKinds(ctx context.Context, indexNames []string, fetch MappingFetcher, verifyAbsent []string, force bool) (map[string]metafilter.FieldKind, bool, error) {
	merged := make(map[string]metafilter.FieldKind)
	cachedAbsence := false
	for _, indexName := range indexNames {
		kinds, cached, err := k.kindsFor(ctx, indexName, fetch, force)
		if err != nil {
			return nil, false, err
		}
		if cached && anyAbsent(kinds, verifyAbsent) {
			cachedAbsence = true
		}
		for path, kind := range kinds {
			if seen, ok := merged[path]; ok && seen != kind {
				merged[path] = metafilter.FieldKindUnknown
				continue
			}
			merged[path] = kind
		}
	}
	return merged, cachedAbsence, nil
}

// Forget drops what was read about an index. An index created under a name the
// cache has an entry for is not the index that entry describes: the mapping
// starts over, and so must the answer about it.
func (k *MetaFieldKinds) Forget(indexName string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.entries, indexName)
}

func (k *MetaFieldKinds) kindsFor(ctx context.Context, indexName string, fetch MappingFetcher, force bool) (map[string]metafilter.FieldKind, bool, error) {
	if !force {
		k.mu.Lock()
		entry, cached := k.entries[indexName]
		k.mu.Unlock()
		if cached && time.Since(entry.read) < metaFieldKindsTTL {
			return entry.kinds, true, nil
		}
	}

	response, err := fetch(ctx, indexName)
	if err != nil {
		return nil, false, err
	}
	kinds := ParseFieldKinds(response)

	k.mu.Lock()
	if k.entries == nil {
		k.entries = make(map[string]metaFieldKindsEntry)
	}
	k.entries[indexName] = metaFieldKindsEntry{kinds: kinds, read: time.Now()}
	k.mu.Unlock()
	return kinds, false, nil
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
