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

import { Operator } from '@/constants/agent';
import {
  CanvasChecklistInputs,
  CanvasIssue,
  CanvasIssueType,
  IssueTarget,
} from './types';

type Form = Record<string, any> | undefined;

export function collectMessageMemoryIssues(
  form: Form,
  target: IssueTarget,
  memoryIds?: Set<string>,
): CanvasIssue[] {
  if (
    memoryIds &&
    Array.isArray(form?.memory_ids) &&
    form.memory_ids.some((id: string) => !memoryIds.has(id))
  ) {
    return [
      {
        ...target,
        type: CanvasIssueType.InvalidVariable,
        messageKey: 'flow.memoryUnavailable',
      },
    ];
  }
  return [];
}

/**
 * A model reference that no longer resolves against the current access scope.
 * Categorize and Scored Switch read model lists of their own; everything else
 * validates against the chat-model list.
 */
export function collectModelAvailabilityIssues(
  form: Form,
  label: string | undefined,
  target: IssueTarget,
  inputs: Pick<
    CanvasChecklistInputs,
    'modelValidIds' | 'categorizeModelValidIds' | 'scoringModelValidIds'
  >,
): CanvasIssue[] {
  const validModelIds =
    label === Operator.Categorize
      ? (inputs.categorizeModelValidIds ?? inputs.modelValidIds)
      : label === Operator.ScoredSwitch
        ? inputs.scoringModelValidIds
        : inputs.modelValidIds;
  const modelRef = form?.model_id ?? form?.llm_id;
  if (
    validModelIds &&
    typeof modelRef === 'string' &&
    modelRef &&
    !validModelIds.has(modelRef)
  ) {
    return [
      {
        ...target,
        type: CanvasIssueType.InvalidVariable,
        messageKey: 'common.modelUnavailable',
        blocksRun: label === Operator.Agent,
      },
    ];
  }
  return [];
}
