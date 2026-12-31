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
import { RAGFlowNodeType } from '@/interfaces/database/agent';
import { Edge } from '@xyflow/react';
import { NodeHandleId } from '../../constant';
import { FormSchema as ExeSQLFormSchema } from '../../form/exesql-form/use-submit-form';
import {
  embeddedToolApiKey,
  isApiKeyRequiredTool,
  isBlankApiKey,
  resolvedFamulorApiKeyCheck,
} from './api-key';
import { collectRetrievalBindingIssues } from './retrieval';
import { collectSearchFilterIssues } from './search-filter';
import { CanvasIssue, CanvasIssueType, IssueTarget } from './types';

function findToolCanvasNode(
  edges: Edge[],
  nodeMap: Map<string, RAGFlowNodeType>,
  agentNodeId: string,
) {
  const toolNodeId = edges.find(
    (edge) =>
      edge.source === agentNodeId && edge.sourceHandle === NodeHandleId.Tool,
  )?.target;
  return toolNodeId ? nodeMap.get(toolNodeId) : undefined;
}

function hasIncompleteAgentTools(tools: unknown): boolean {
  if (!Array.isArray(tools)) return tools != null;
  return tools.some((tool) => {
    if (typeof tool === 'string') return !tool.trim();
    if (!tool || typeof tool !== 'object') return true;
    const name = [tool.component_name, tool.tool_name, tool.name].find(
      (value) => typeof value === 'string' && value.trim(),
    );
    return (
      !name ||
      (name.toLowerCase() === 'agent' &&
        hasIncompleteAgentTools(tool.params?.tools))
    );
  });
}

/**
 * Agent node: the model and the embedded tool list, including every tool's
 * own params (search filters, ExeSQL form, Retrieval bindings, API key).
 */
export function collectAgentIssues(
  node: RAGFlowNodeType,
  target: IssueTarget,
  {
    edges,
    nodeMap,
    memoryIds,
    staleDatasetIds,
  }: {
    edges: Edge[];
    nodeMap: Map<string, RAGFlowNodeType>;
    memoryIds?: Set<string>;
    staleDatasetIds?: Set<string>;
  },
): CanvasIssue[] {
  const form = node.data?.form;
  const issues: CanvasIssue[] = [];

  if (hasIncompleteAgentTools(form?.tools)) {
    issues.push({
      ...target,
      type: CanvasIssueType.MissingRequired,
      messageKey: 'flow.agentToolsMissing',
      blocksRun: true,
    });
  }

  // Not gated on editedNodeFormIds: a canvas loaded from storage with an
  // empty model must flag on the very next render, not only after edits.
  const modelRef = form?.model_id ?? form?.llm_id;
  if (typeof modelRef !== 'string' || !modelRef.trim()) {
    issues.push({
      ...target,
      type: CanvasIssueType.MissingRequired,
      messageKey: 'flow.agentModelMissing',
      blocksRun: true,
    });
  }

  if (Array.isArray(form?.tools)) {
    const toolNode = findToolCanvasNode(edges, nodeMap, node.id);
    for (const tool of form.tools) {
      const isRetrieval = tool?.component_name === Operator.Retrieval;
      const needsApiKey = isApiKeyRequiredTool(tool);
      // Point at the concrete tool under the concrete agent — the Tool
      // canvas node's own name is just the operator label (legacy canvases
      // even carry the raw i18n key), which says nothing about which tool
      // is broken.
      const toolTarget: IssueTarget = {
        nodeId: toolNode?.id ?? node.id,
        toolId: toolNode ? tool.id || tool.component_name : undefined,
        nodeName: `${node.data?.name ?? node.id} / ${
          tool.name || tool.component_name
        }`,
        operatorLabel: tool.component_name ?? Operator.Tool,
      };
      issues.push(...collectSearchFilterIssues(tool?.params, toolTarget));
      // Embedded ExeSQL tools omit `sql` (the agent writes it), which the
      // schema allows; the connection fields are validated the same way as
      // the standalone node.
      if (
        tool?.component_name === Operator.ExeSQL &&
        !ExeSQLFormSchema.safeParse(tool.params).success
      ) {
        issues.push({
          ...toolTarget,
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.nodeFormInvalid',
          blocksRun: true,
        });
      }
      if (isRetrieval) {
        issues.push(
          ...collectRetrievalBindingIssues(tool?.params, toolTarget, {
            memoryIds,
            staleDatasetIds,
          }),
        );
      }
      const famulorCheck = resolvedFamulorApiKeyCheck(tool, form);
      const missingApiKey = famulorCheck
        ? famulorCheck.required && isBlankApiKey(famulorCheck.apiKey)
        : needsApiKey && isBlankApiKey(embeddedToolApiKey(tool, form));
      if (missingApiKey) {
        issues.push({
          ...toolTarget,
          ...(typeof tool === 'string'
            ? {
                nodeName: (node.data?.name ?? node.id) + ' / ' + tool,
                operatorLabel: 'Famulor',
              }
            : {}),
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.apiKeyMissing',
        });
      }
    }
  }

  return issues;
}
