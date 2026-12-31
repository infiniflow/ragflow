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

//go:build !ee

package knowledge_compile

import (
	"context"

	"gorm.io/gorm"

	"ragflow/internal/engine"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
)

func withKnowledgeCompileLLMProgress(
	ctx context.Context,
	_, _ string,
) (context.Context, func()) {
	return ctx, func() {}
}

// SubmitCompilerLLMJobs preserves pool submission without enterprise progress reporting.
func SubmitCompilerLLMJobs(ctx context.Context, jobs []CompilerJob) error {
	return SubmitCompilerJobs(ctx, jobs)
}

// newWikiPageVersionRecorder returns no recorder in the community edition: wiki
// page history is an enterprise feature, so a compilation never reads or writes
// the page commit chain here.
func newWikiPageVersionRecorder(_ engine.DocEngine, _ *gorm.DB) pageVersionRecorder {
	return nil
}

// This build keeps no dataset version history, so there is no version to record a
// wiki compile pointer under and no restore that could ask for one. These are the
// implementations the shared ingestion code links against here.
//
// Recording nothing is not a loss: without versions nothing can move the wiki back
// to an earlier pointer, so the pointer the engine holds is always the current one
// and is never replayed.

// RecordWikiActiveVersions is a no-op without dataset versions.
func RecordWikiActiveVersions(context.Context, *gorm.DB, int64, []kccommon.WikiMapActiveState) error {
	return nil
}

// ReplayWikiActiveStates yields no pointer without dataset versions.
func ReplayWikiActiveStates(context.Context, *gorm.DB, string, string, []string, int64) ([]kccommon.WikiMapActiveState, error) {
	return nil, nil
}

// WriteWikiMapActiveStates writes nothing back without dataset versions.
func WriteWikiMapActiveStates(context.Context, *gorm.DB, engine.DocEngine, []kccommon.WikiMapActiveState) error {
	return nil
}

// Graph page version recording is only available in the enterprise edition.
func (c *Consumer) recordCompiledDocumentGraphPageCommits(ctx context.Context, tenant, kb string, products []kccommon.Product, completedDocs []string) {
}

func (c *Consumer) recordCompiledGraphPageCommits(ctx context.Context, tenant, kb string, templateIDs, documentIDs []string) {
}
