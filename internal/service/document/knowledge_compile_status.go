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

package document

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"ragflow/internal/common"
	"ragflow/internal/engine"
	"ragflow/internal/engine/types"
	kccommon "ragflow/internal/ingestion/component/knowledge_compiler/common"
	"ragflow/internal/ingestion/knowledge_compile"

	"go.uber.org/zap"
)

// publishKnowledgeCompileStatusChange notifies the dataset-level consumer when
// a document's retrieval availability changes. Documents without compiled
// products do not wake the consumer because they cannot contribute to any
// dataset-level knowledge artifact.
func (s *DocumentService) publishKnowledgeCompileStatusChange(ctx context.Context, tenantID, datasetID, documentID string, status int) {
	variants, taskTypes, err := s.documentKnowledgeCompileTypes(ctx, tenantID, datasetID, documentID)
	if err != nil {
		common.Warn("document mutation: failed to resolve knowledge compile variants",
			zap.String("document_id", documentID), zap.Error(err))
		return
	}
	if len(variants) == 0 {
		return
	}
	var publishErr error
	if status == 0 {
		publishErr = knowledge_compile.PublishDisabled(ctx, tenantID, datasetID, documentID, variants, taskTypes)
	} else {
		publishErr = knowledge_compile.PublishEnabled(ctx, tenantID, datasetID, documentID, variants, taskTypes)
	}
	if publishErr != nil {
		common.Warn("document mutation: failed to publish knowledge compile status change",
			zap.String("document_id", documentID), zap.Int("status", status), zap.Error(publishErr))
	}
}

func (s *DocumentService) documentKnowledgeCompileTypes(ctx context.Context, tenantID, datasetID, documentID string) ([]string, []string, error) {
	if s.docEngine == nil {
		return nil, nil, nil
	}
	seenVariants := make(map[string]struct{})
	seenTaskTypes := make(map[string]struct{})
	fields := []string{"compile_kwd", "compilation_template_kind_kwd", "type_kwd"}
	err := engine.VisitChunkGroups(ctx, s.docEngine, types.ChunkGroupRequest{
		IndexName:          fmt.Sprintf("ragflow_%s", tenantID),
		DatasetID:          datasetID,
		Fields:             fields,
		ScalarFields:       fields,
		Filter:             map[string]any{"doc_id": []string{documentID}},
		RequireAnyField:    []string{"compile_kwd", "compilation_template_kind_kwd"},
		IncludeUnavailable: true,
	}, cleanupBatchTimeout, func(group types.ChunkGroup) error {
		row := group.Fields
		if types.IsNavigationRow(row) {
			return nil
		}
		kind := types.CompilationKind(row)
		variant, variantErr := kccommon.KindToVariant(kind)
		if variantErr != nil {
			variant, variantErr = knowledge_compile.KwdToVariant(strings.TrimSpace(documentStoreString(row["compile_kwd"])))
		}
		if variantErr == nil {
			seenVariants[string(variant)] = struct{}{}
			taskType, taskTypeErr := kccommon.KindToTaskType(kind)
			if taskTypeErr != nil {
				taskType = kccommon.VariantToTaskType(variant)
			}
			if taskType != "" {
				seenTaskTypes[taskType] = struct{}{}
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	variants := make([]string, 0, len(seenVariants))
	for variant := range seenVariants {
		variants = append(variants, variant)
	}
	sort.Strings(variants)
	taskTypes := make([]string, 0, len(seenTaskTypes))
	for taskType := range seenTaskTypes {
		taskTypes = append(taskTypes, taskType)
	}
	sort.Strings(taskTypes)
	return variants, taskTypes, nil
}
