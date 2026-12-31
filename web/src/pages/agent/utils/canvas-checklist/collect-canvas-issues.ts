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
import { collectAgentIssues } from './agent-issues';
import { isApiKeyRequiredOperator, isBlankApiKey } from './api-key';
import {
  buildBeginInputKeys,
  collectOrphanNodeIds,
  findBeginNode,
} from './graph';
import {
  createReferenceValidationContext,
  collectNodeReferenceIssues,
} from './references';
import {
  collectCompilerIssues,
  collectDataOperationsIssues,
  collectDelimiterIssues,
  collectExeSQLIssues,
  collectExtractorIssues,
  collectInvokeIssues,
  collectIterationIssues,
  collectLoopIssues,
  collectMessageRequiredIssues,
  collectParserIssues,
  collectUserFillUpIssues,
  collectVariableAggregatorIssues,
  collectVariableAssignerIssues,
} from './required-fields';
import {
  collectMessageMemoryIssues,
  collectModelAvailabilityIssues,
} from './resource-issues';
import { collectRetrievalBindingIssues } from './retrieval';
import { collectSearchFilterIssues } from './search-filter';
import {
  CanvasChecklistInputs,
  CanvasIssue,
  CanvasIssueType,
  IssueTarget,
} from './types';

/**
 * Canvas checklist issue collection. Everything graph-derived (orphan steps,
 * dangling variable references, missing required fields, bad embedded tools)
 * is computed synchronously from nodes/edges, while external resources
 * (memories, models, datasets, compilation template groups) arrive as
 * ready-made Sets — `undefined` means "lookup not settled yet" and skips that
 * check so a slow request never produces false issues.
 */
export function collectCanvasIssues({
  nodes,
  edges,
  editedNodeFormIds,
  memoryIds,
  modelValidIds,
  categorizeModelValidIds,
  scoringModelValidIds,
  staleDatasetIds,
  compilationTemplateGroupIds,
  variables,
}: CanvasChecklistInputs): CanvasIssue[] {
  const beginNode = findBeginNode(nodes);
  const beginInputKeys = buildBeginInputKeys(beginNode);
  const orphanNodeIds = collectOrphanNodeIds(nodes, edges);
  const editedNodeIds = new Set(editedNodeFormIds);

  const nodeMap = new Map(nodes.map((x) => [x.id, x]));
  const childIdsByParent = new Map<string, string[]>();
  for (const node of nodes) {
    if (node.parentId) {
      const childIds = childIdsByParent.get(node.parentId) ?? [];
      childIds.push(node.id);
      childIdsByParent.set(node.parentId, childIds);
    }
  }
  const referenceCtx = createReferenceValidationContext({
    nodeMap,
    childIdsByParent,
    edges,
    beginInputKeys,
    variables,
  });

  const issues: CanvasIssue[] = [];

  for (const node of nodes) {
    const label = node.data?.label;
    const form = node.data?.form;
    const target: IssueTarget = {
      nodeId: node.id,
      nodeName: node.data?.name ?? node.id,
      operatorLabel: label ?? '',
    };

    if (orphanNodeIds.has(node.id)) {
      issues.push({
        ...target,
        type: CanvasIssueType.Orphan,
        messageKey: 'flow.issueNotConnected',
      });
    }

    if (label === Operator.Message) {
      issues.push(...collectMessageRequiredIssues(form, target));
    }

    issues.push(...collectSearchFilterIssues(form, target));

    if (label === Operator.UserFillUp) {
      issues.push(...collectUserFillUpIssues(form, target));
    }

    if (label === Operator.DataOperations) {
      issues.push(...collectDataOperationsIssues(form, target));
    }

    if (label === Operator.Invoke) {
      issues.push(...collectInvokeIssues(form, target));
    }

    if (label === Operator.Loop) {
      issues.push(...collectLoopIssues(form, target));
    }

    if (label === Operator.Iteration) {
      issues.push(...collectIterationIssues(form, target));
    }

    if (label === Operator.ExeSQL) {
      issues.push(...collectExeSQLIssues(form, target));
    }

    issues.push(...collectDelimiterIssues(form, target));

    if (label === Operator.VariableAggregator) {
      issues.push(...collectVariableAggregatorIssues(form, target));
    }

    if (isApiKeyRequiredOperator(label) && isBlankApiKey(form?.api_key)) {
      issues.push({
        ...target,
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.apiKeyMissing',
      });
    }

    if (label === Operator.Retrieval) {
      issues.push(
        ...collectRetrievalBindingIssues(form, target, {
          memoryIds,
          staleDatasetIds,
        }),
      );
    }

    if (label === Operator.Agent) {
      issues.push(
        ...collectAgentIssues(node, target, {
          edges,
          nodeMap,
          memoryIds,
          staleDatasetIds,
        }),
      );
    }

    if (label === Operator.Extractor) {
      issues.push(...collectExtractorIssues(form, target));
    }

    if (label === Operator.Compiler) {
      issues.push(
        ...collectCompilerIssues(form, target, compilationTemplateGroupIds),
      );
    }

    if (label === Operator.Parser) {
      issues.push(
        ...collectParserIssues(form, target, editedNodeIds.has(node.id)),
      );
    }

    if (label === Operator.VariableAssigner) {
      issues.push(
        ...collectVariableAssignerIssues(
          form,
          target,
          editedNodeIds.has(node.id),
        ),
      );
    }

    if (label === Operator.Message) {
      issues.push(...collectMessageMemoryIssues(form, target, memoryIds));
    }

    issues.push(
      ...collectModelAvailabilityIssues(form, label, target, {
        modelValidIds,
        categorizeModelValidIds,
        scoringModelValidIds,
      }),
    );

    issues.push(...collectNodeReferenceIssues(node, target, referenceCtx));
  }

  return issues;
}
