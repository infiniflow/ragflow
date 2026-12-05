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

package knowledge_compile

import (
	"context"

	"ragflow/internal/entity"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

// pageVersionRecorder keeps the wiki page history a compilation writes. It is
// the enterprise seam: the community build records no page history, so the
// factory in wiki_page_version_stub.go returns nil and every call site skips
// the audit work.
type pageVersionRecorder interface {
	// ExistingContent reads the bodies the pages in products currently hold.
	// A missing key means the page has no stored content yet.
	ExistingContent(ctx context.Context, tenant, kb string, products []kccommon.Product) (map[string]string, error)
	// RecordGenerated records the pages a merge just wrote.
	RecordGenerated(ctx context.Context, kb string, products []kccommon.Product, existing map[string]string)
	// RecordRemovals records the pages ids removes from kb.
	RecordRemovals(ctx context.Context, tenant, kb string, ids []string, comment string)
	// RecordAllRemovals records every page a clear removes from kb.
	RecordAllRemovals(ctx context.Context, tenant, kb string, comment string, includeSections bool)
}

// versionRecorder returns the recorder this writer uses. A writer built by a
// test may inject one; otherwise the edition decides whether page history is
// recorded at all.
func (w engineWriter) versionRecorder() pageVersionRecorder {
	if w.pageVersionRecorder != nil {
		return w.pageVersionRecorder
	}
	return newWikiPageVersionRecorder(w.eng, w.db)
}

// artifactRegenVersionRecorder appends the dataset version a compilation's page
// writes deserve.
//
// It is a seam rather than a direct call because this package cannot import the
// version writer: datasetversion imports the dataset service (its configuration
// diff), and the dataset service imports this package, so the import would be a
// cycle. The ingestion composition root installs the writer once at startup -
// the same arrangement SetWikiDirtyCompiler uses for the document-level compiler
// that lives above this package.
//
// Nil means nothing is installed: the community edition keeps no dataset
// history, and a build that installs no writer records nothing.
var artifactRegenVersionRecorder func(ctx context.Context, datasetID string, changes []entity.DatasetVersionChange) (int64, error)

// SetArtifactRegenVersionRecorder installs the writer that records the dataset
// version produced by a Wiki page regeneration. It is called once from the
// composition root; a nil writer is ignored.
func SetArtifactRegenVersionRecorder(recorder func(context.Context, string, []entity.DatasetVersionChange) (int64, error)) {
	artifactRegenVersionRecorder = recorder
}
