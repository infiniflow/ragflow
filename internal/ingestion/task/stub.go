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

package task

import (
	"context"
	"time"

	kc "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/knowledge_compile"
)

type pipelinePreviewResult struct{}

func (*TaskContext) IsDebug() bool { return false }
func (*PipelineExecutor) previewOutput(context.Context, map[string]any, time.Time) (*PipelineResult, bool) {
	return nil, false
}
func (*PipelineExecutor) previewTaskID() string { return "" }
func (*PipelineExecutor) preparePreviewInputs(_ string, _ map[string]any, params map[string]any) map[string]any {
	return params
}
func (*PipelineExecutor) publishPreviewResult(string, map[string]any) {}

func (*PipelineExecutor) configurePreview() {}

// recordWikiActiveVersion is a no-op here: this build keeps no dataset versions,
// so there is no version to file the pointer under and nothing that could ask for
// it. The head version is not even read - the compile path stays as expensive as
// it was before.
func recordWikiActiveVersion(context.Context, knowledge_compile.WikiDirtyRequest, []kc.WikiMapActiveState) {
}

func (*PipelineExecutor) prepareRecordChunks(context.Context, []map[string]any) error {
	return nil
}
