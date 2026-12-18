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

package component

import (
	"context"
	"fmt"

	"gorm.io/gorm"

	"ragflow/internal/blobs"
	"ragflow/internal/dao"
	"ragflow/internal/entity"
	"ragflow/internal/storage"
)

// DocumentStorageRef is the resolved backing storage location for a document.
// It is exported so higher-level integration tests can inject doc_id resolution
// without reaching into DAO state.
//
// Kind tells the reader which pair of fields is meaningful: KindObject uses
// Bucket/Path (a key in RAGFlow's object storage), KindLocator uses
// SourceType/Locator (bytes stay at a zero-copy source).
type DocumentStorageRef struct {
	Name string
	Kind blobs.Kind

	Bucket string
	Path   string

	SourceType string
	Locator    string

	documentLocation *string
}

// ResolveDocumentStorageOverride is the narrow test seam for doc_id-driven
// storage resolution. Production leaves this nil and uses DAO-backed lookup.
var ResolveDocumentStorageOverride func(docID string) (*DocumentStorageRef, error)

// FetchBinary downloads the raw object stored at (bucket, path). It is
// exported so downstream components (e.g. the chunker, which re-acquires
// the source PDF to crop section images on demand) can reuse the same
// storage resolution the Parser uses.
func FetchBinary(ctx context.Context, bucket, path string) ([]byte, error) {
	storageImpl := resolveStorage()
	if storageImpl == nil {
		return nil, fmt.Errorf("no storage backend registered")
	}
	// The storage layer takes ctx and honors it, so a cancellation surfaces
	// through Get itself; no extra goroutine is needed to abort early.
	data, err := storageImpl.Get(ctx, bucket, path)
	if err != nil {
		return nil, fmt.Errorf("storage.Get(%q, %q): %w", bucket, path, err)
	}
	return data, nil
}

// IsLocator reports whether the document is read in place at its source.
func (r *DocumentStorageRef) IsLocator() bool {
	return r != nil && r.Kind == blobs.KindLocator
}

// FetchRef reads the bytes a resolved document points at. Zero-copy documents
// go through their source; every other document keeps reading object storage.
func FetchRef(ctx context.Context, ref *DocumentStorageRef) ([]byte, error) {
	if ref == nil {
		return nil, fmt.Errorf("document storage reference is nil")
	}
	if ref.Kind == blobs.KindLocator {
		return blobs.FetchLimited(ctx, blobs.Ref{
			Kind:       blobs.KindLocator,
			SourceType: ref.SourceType,
			Locator:    ref.Locator,
		}, blobs.MaxFetchBytes)
	}
	return FetchBinary(ctx, ref.Bucket, ref.Path)
}

func resolveStorage() storage.Storage {
	if SetStorageFactoryOverride != nil {
		if s := SetStorageFactoryOverride(); s != nil {
			return s
		}
	}
	return storage.GetStorageFactory().GetStorage()
}

// ResolveDocumentStorage maps a document ID to its backing storage
// location. It is exported so downstream components can re-acquire the
// source PDF without threading the raw bytes across the component
// boundary.
func ResolveDocumentStorage(ctx context.Context, db *gorm.DB, docID string) (*DocumentStorageRef, error) {
	if ResolveDocumentStorageOverride != nil {
		return ResolveDocumentStorageOverride(docID)
	}

	doc, err := dao.NewDocumentDAO().GetByID(ctx, db, docID)
	if err != nil {
		return nil, err
	}
	ref := &DocumentStorageRef{Name: documentNameOrID(doc), documentLocation: doc.Location}

	// A document that carries a source locator is read in place. It never has
	// an object copy, so the file-manager branch below would only find a row
	// with an empty location.
	if doc.SourceLocator != nil && *doc.SourceLocator != "" {
		ref.Kind = blobs.KindLocator
		ref.SourceType = doc.SourceType
		ref.Locator = *doc.SourceLocator
		return ref, nil
	}

	mappings, err := dao.NewFile2DocumentDAO().GetByDocumentID(ctx, db, doc.ID)
	if err != nil {
		return nil, err
	}
	if len(mappings) > 0 && mappings[0].FileID != nil && *mappings[0].FileID != "" {
		file, err := dao.NewFileDAO().GetByID(ctx, db, *mappings[0].FileID)
		if err != nil {
			return nil, err
		}
		if file.SourceType == "" || entity.FileSource(file.SourceType) == entity.FileSourceLocal {
			if file.Location == nil || *file.Location == "" {
				return nil, fmt.Errorf("file location is empty")
			}
			ref.Bucket = file.ParentID
			ref.Path = *file.Location
			return ref, nil
		}
	}
	if doc.Location == nil || *doc.Location == "" {
		return nil, fmt.Errorf("document location is empty")
	}
	ref.Bucket = doc.KbID
	ref.Path = *doc.Location
	return ref, nil
}

func resolveDocumentName(ctx context.Context, db *gorm.DB, docID string) (string, error) {
	if ResolveDocumentStorageOverride != nil {
		ref, err := ResolveDocumentStorageOverride(docID)
		if err != nil {
			return "", err
		}
		if ref != nil && ref.Name != "" {
			return ref.Name, nil
		}
	}
	doc, err := dao.NewDocumentDAO().GetByID(ctx, db, docID)
	if err != nil {
		return "", err
	}
	return documentNameOrID(doc), nil
}

func documentNameOrID(doc *entity.Document) string {
	if doc != nil && doc.Name != nil && *doc.Name != "" {
		return *doc.Name
	}
	if doc != nil {
		return doc.ID
	}
	return ""
}
