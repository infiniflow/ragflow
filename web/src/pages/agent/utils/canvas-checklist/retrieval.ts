/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

import { RetrievalFrom } from '@/constants/agent';
import isPlainObject from 'lodash/isPlainObject';
import { CanvasIssue, CanvasIssueType, IssueTarget } from './types';

// An absent binding counts as empty. Switching the source to memories writes
// no `memory_ids` key until a memory is picked, so requiring an actual array
// here would let an unbound node through.
const isEmptyIdList = (ids: unknown) => !Array.isArray(ids) || ids.length === 0;

/**
 * Params persisted before `retrieval_from` existed carry only one of the two
 * bindings, so infer the source from whichever is populated. A node with
 * neither falls back to Dataset, matching the form's default selection.
 */
function resolveRetrievalFrom(params: Record<string, any>): RetrievalFrom {
  const source = params.retrieval_from;
  if (source === RetrievalFrom.Memory || source === RetrievalFrom.Dataset) {
    return source;
  }
  return !isEmptyIdList(params.memory_ids) &&
    isEmptyIdList(params.dataset_ids ?? params.kb_ids)
    ? RetrievalFrom.Memory
    : RetrievalFrom.Dataset;
}

/**
 * Shared by Retrieval nodes and Agent-embedded Retrieval tools. Emptiness is
 * asserted directly instead of re-parsing the form schema so a binding still
 * counts when it is keyed on the legacy `kb_ids`
 * (ported from find-invalid-retrieval.ts).
 */
export function collectRetrievalBindingIssues(
  params: Record<string, any> | undefined,
  target: IssueTarget,
  inputs: {
    memoryIds?: Set<string>;
    staleDatasetIds?: Set<string>;
  },
): CanvasIssue[] {
  if (!params || !isPlainObject(params)) {
    return [];
  }
  const { memoryIds, staleDatasetIds } = inputs;
  const issues: CanvasIssue[] = [];
  const datasetIds = params.dataset_ids ?? params.kb_ids;
  const isMemory = resolveRetrievalFrom(params) === RetrievalFrom.Memory;

  if (!isMemory && isEmptyIdList(datasetIds)) {
    issues.push({
      ...target,
      type: CanvasIssueType.MissingRequired,
      messageKey: 'flow.retrievalDatasetMissing',
    });
  }
  if (isMemory && isEmptyIdList(params.memory_ids)) {
    issues.push({
      ...target,
      type: CanvasIssueType.MissingRequired,
      messageKey: 'flow.retrievalMemoryMissing',
    });
  }
  if (
    staleDatasetIds &&
    !isMemory &&
    Array.isArray(datasetIds) &&
    datasetIds.some((id: string) => staleDatasetIds.has(id))
  ) {
    issues.push({
      ...target,
      type: CanvasIssueType.InvalidVariable,
      messageKey: 'chat.datasetUnavailable',
    });
  }
  if (
    memoryIds &&
    isMemory &&
    Array.isArray(params.memory_ids) &&
    params.memory_ids.some((id: string) => !memoryIds.has(id))
  ) {
    issues.push({
      ...target,
      type: CanvasIssueType.InvalidVariable,
      messageKey: 'flow.memoryUnavailable',
    });
  }
  return issues;
}
