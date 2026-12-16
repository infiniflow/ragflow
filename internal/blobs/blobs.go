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

// Package blobs resolves "where are this document's bytes" and reads them.
//
// A document carries one of two kinds of address:
//
//   - KindObject: bytes live in RAGFlow's object storage at (bucket, key). This
//     is every document RAGFlow owns a copy of, and it is the only kind that
//     existed before zero-copy sources.
//   - KindLocator: bytes stay at the source and are read through the connector
//     that produced the document (SourceType names it, Locator is the
//     source-native path). Nothing is copied.
//
// The package is a leaf: it depends on the entity and DAO layers and on no
// service, ingestion or syncer code, so both the ingestion path and the
// document service can resolve a document without an import cycle. Connectors
// register themselves as Resolvers from their own package.
package blobs

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"

	"gorm.io/gorm"

	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/storage"
)

// MaxFetchBytes bounds one whole-file read. The parse path still materialises a
// document in memory, so a zero-copy source must not be able to hand the
// process an unbounded file.
const MaxFetchBytes int64 = 512 << 20

// Kind says where a document's bytes are.
type Kind int

const (
	// KindObject means RAGFlow holds a copy in object storage.
	KindObject Kind = iota
	// KindLocator means the bytes stay at the source.
	KindLocator
)

func (k Kind) String() string {
	switch k {
	case KindLocator:
		return "locator"
	default:
		return "object"
	}
}

// Ref is a resolved document address.
type Ref struct {
	Kind Kind

	// Object address (Kind == KindObject).
	Bucket string
	Key    string

	// Source address (Kind == KindLocator). SourceType is the document's
	// "source/connectorID" namespace; Locator is the source-native path.
	SourceType string
	Locator    string
}

// Resolver opens one source family's bytes. A source registers itself under the
// name its documents carry in SourceType (the part before the first "/").
type Resolver interface {
	OpenLocator(ctx context.Context, sourceType, locator string) (io.ReadCloser, int64, error)
}

var registry sync.Map // source name -> Resolver

// Register installs the resolver for a source family. It is called from the
// connector package that implements the source.
func Register(source string, resolver Resolver) {
	source = strings.TrimSpace(strings.ToLower(source))
	if source == "" || resolver == nil {
		return
	}
	registry.Store(source, resolver)
}

// Registered reports whether a source family can be read in place.
func Registered(source string) bool {
	_, ok := registry.Load(strings.ToLower(strings.TrimSpace(source)))
	return ok
}

// SourceName returns the source family of a document source type
// ("filesystem/<connectorID>" -> "filesystem").
func SourceName(sourceType string) string {
	if i := strings.IndexByte(sourceType, '/'); i >= 0 {
		return strings.ToLower(sourceType[:i])
	}
	return strings.ToLower(strings.TrimSpace(sourceType))
}

func resolverFor(sourceType string) (Resolver, error) {
	name := SourceName(sourceType)
	if name == "" {
		return nil, fmt.Errorf("document has no source type for its locator")
	}
	value, ok := registry.Load(name)
	if !ok {
		return nil, fmt.Errorf("source %q cannot be read in place", name)
	}
	return value.(Resolver), nil
}

// Resolve maps a document row to its address. Documents that carry a locator
// are read through their source; everything else keeps the exact resolution
// uploads and synced copies used before, including the file-manager branch.
func Resolve(ctx context.Context, db *gorm.DB, doc *entity.Document) (Ref, error) {
	if doc == nil {
		return Ref{}, fmt.Errorf("document is nil")
	}
	if doc.SourceLocator != nil && *doc.SourceLocator != "" {
		return Ref{
			Kind:       KindLocator,
			SourceType: doc.SourceType,
			Locator:    *doc.SourceLocator,
		}, nil
	}

	// A nil database means the caller holds no file-manager linkage to consult
	// (unit callers and pure resolution); the document's own columns are then
	// authoritative.
	if db != nil {
		mappings, err := dao.NewFile2DocumentDAO().GetByDocumentID(ctx, db, doc.ID)
		if err != nil {
			return Ref{}, err
		}
		if len(mappings) > 0 && mappings[0].FileID != nil && *mappings[0].FileID != "" {
			file, err := dao.NewFileDAO().GetByID(ctx, db, *mappings[0].FileID)
			if err != nil {
				return Ref{}, err
			}
			if file != nil && (file.SourceType == "" || entity.FileSource(file.SourceType) == entity.FileSourceLocal) {
				if file.Location == nil || *file.Location == "" {
					return Ref{}, fmt.Errorf("file location is empty")
				}
				return Ref{Kind: KindObject, Bucket: file.ParentID, Key: *file.Location}, nil
			}
		}
	}

	if doc.Location == nil || *doc.Location == "" {
		return Ref{}, fmt.Errorf("document location is empty")
	}
	return Ref{Kind: KindObject, Bucket: doc.KbID, Key: *doc.Location}, nil
}

// ResolveByID is Resolve for callers that hold a document id.
func ResolveByID(ctx context.Context, db *gorm.DB, docID string) (*entity.Document, Ref, error) {
	doc, err := dao.NewDocumentDAO().GetByID(ctx, db, docID)
	if err != nil {
		return nil, Ref{}, err
	}
	ref, err := Resolve(ctx, db, doc)
	if err != nil {
		return nil, Ref{}, err
	}
	return doc, ref, nil
}

// Fetch reads a resolved document in full, honouring MaxFetchBytes.
func Fetch(ctx context.Context, ref Ref) ([]byte, error) {
	return FetchLimited(ctx, ref, MaxFetchBytes)
}

// FetchLimited is Fetch with an explicit ceiling.
func FetchLimited(ctx context.Context, ref Ref, maxBytes int64) ([]byte, error) {
	switch ref.Kind {
	case KindLocator:
		resolver, err := resolverFor(ref.SourceType)
		if err != nil {
			return nil, err
		}
		reader, size, err := resolver.OpenLocator(ctx, ref.SourceType, ref.Locator)
		if err != nil {
			return nil, err
		}
		defer func() { _ = reader.Close() }()
		if size > maxBytes {
			return nil, fmt.Errorf("source file is %d bytes, which exceeds the %d-byte read limit", size, maxBytes)
		}
		data, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > maxBytes {
			return nil, fmt.Errorf("source file exceeds the %d-byte read limit", maxBytes)
		}
		return data, nil
	case KindObject:
		storageImpl := storage.GetStorageFactory().GetStorage()
		if storageImpl == nil {
			return nil, fmt.Errorf("no storage backend registered")
		}
		data, err := storageImpl.Get(ctx, ref.Bucket, ref.Key)
		if err != nil {
			return nil, fmt.Errorf("storage.Get(%q, %q): %w", ref.Bucket, ref.Key, err)
		}
		return data, nil
	default:
		return nil, fmt.Errorf("unknown document address kind %d", ref.Kind)
	}
}
