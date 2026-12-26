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
import { filterAllUpstreamNodeIds, getNodeOutputs } from '@/utils/canvas-util';
import { Edge } from '@xyflow/react';
import isEmpty from 'lodash/isEmpty';
import isPlainObject from 'lodash/isPlainObject';
import { BeginId, LoopUnaryOperators, VariableRegex } from '../../constant';
import { CanvasIssue, CanvasIssueType, IssueTarget } from './types';

// Node ids are `${operator}:${humanId()}` (e.g. `Agent:HipSignsRhyme`); legacy
// DSLs use numeric suffixes (`answer:0`). The colon is mandatory so llm ids
// (`model@instance@provider`), e-mail addresses and URLs never parse as node
// references.
const BareNodeReferenceRegex =
  /^([A-Za-z][A-Za-z0-9_]*):([A-Za-z0-9][A-Za-z0-9_-]*)@(\S+)$/;

// Bare begin-input references (`begin@key` as a whole field value); anchored so
// prose merely starting with `begin@` is not mistaken for a reference.
const BareBeginReferenceRegex = new RegExp(`^${BeginId}@\\S+$`);
const ConversationVariablePrefix = 'env.';

// Free-text fields whose content must never be scanned for references.
const SkippedFormKeys = new Set(['code', 'password']);

function collectStrings(value: unknown): string[] {
  if (typeof value === 'string') {
    return [value];
  }
  if (Array.isArray(value)) {
    return value.flatMap(collectStrings);
  }
  if (isPlainObject(value)) {
    return Object.values(value as Record<string, unknown>).flatMap(
      collectStrings,
    );
  }
  return [];
}

function collectFormStrings(
  form: Record<string, any>,
  skippedKeys: Set<string>,
): string[] {
  return Object.entries(form).flatMap(([key, value]) =>
    skippedKeys.has(key) ? [] : collectStrings(value),
  );
}

function extractReferencesFromText(text: string): string[] {
  const references: string[] = [];
  for (const match of text.matchAll(VariableRegex)) {
    if (match[1]) {
      references.push(match[1]);
    }
  }
  if (BareNodeReferenceRegex.test(text) || BareBeginReferenceRegex.test(text)) {
    references.push(text);
  }
  return references;
}

export type ReferenceValidationContext = {
  nodeMap: Map<string, RAGFlowNodeType>;
  childIdsByParent: Map<string, string[]>;
  edges: Edge[];
  beginInputKeys: Set<string>;
  variables?: Record<string, any>;
  reachableCache: Map<string, Set<string>>;
};

export function createReferenceValidationContext(
  input: Omit<ReferenceValidationContext, 'reachableCache'>,
): ReferenceValidationContext {
  return { ...input, reachableCache: new Map() };
}

function buildReachableNodeIds(
  node: RAGFlowNodeType,
  ctx: ReferenceValidationContext,
) {
  // Mirrors the variable picker (useBuildVariableOptions): a node may reference
  // its own upstream, its parent's upstream, and — for Loop parents only — the
  // parent's own outputs.
  const reachable = new Set(filterAllUpstreamNodeIds(ctx.edges, [node.id]));
  const parentId = node.parentId;
  if (parentId) {
    for (const id of filterAllUpstreamNodeIds(ctx.edges, [parentId])) {
      reachable.add(id);
    }
    if (ctx.nodeMap.get(parentId)?.data?.label === Operator.Loop) {
      reachable.add(parentId);
    }
  }

  // A container's own form also reads from inside (loop-termination-condition
  // and iteration dynamic-output pickers): Loop picks from its own loop
  // variables plus child outputs, Iteration's output map picks child outputs —
  // except IterationStart, whose per-item outputs the picker never offers.
  const label = node.data?.label;
  if (label === Operator.Loop || label === Operator.Iteration) {
    for (const childId of ctx.childIdsByParent.get(node.id) ?? []) {
      const childLabel = ctx.nodeMap.get(childId)?.data?.label;
      if (
        label === Operator.Iteration &&
        childLabel === Operator.IterationStart
      ) {
        continue;
      }
      reachable.add(childId);
    }
    if (label === Operator.Loop) {
      reachable.add(node.id);
    }
  }
  return reachable;
}

function isReferenceValid(
  reference: string,
  relaxedUpstream: boolean,
  referencingNode: RAGFlowNodeType,
  ctx: ReferenceValidationContext,
): boolean {
  const atIndex = reference.indexOf('@');

  if (atIndex === -1) {
    // sys.* globals are backend built-ins and always resolvable; only
    // conversation variables (env.*) can dangle when the variable is deleted.
    if (reference.startsWith(ConversationVariablePrefix)) {
      return ctx.variables
        ? reference.slice(ConversationVariablePrefix.length) in ctx.variables
        : true;
    }
    return true;
  }

  const nodeId = reference.slice(0, atIndex);
  const rootOutputKey = reference.slice(atIndex + 1).split('.')[0];

  if (nodeId === BeginId) {
    return ctx.beginInputKeys.has(rootOutputKey);
  }

  const targetNode = ctx.nodeMap.get(nodeId);
  if (!targetNode) {
    return false; // the referenced node was deleted
  }

  if (!relaxedUpstream) {
    let reachable = ctx.reachableCache.get(referencingNode.id);
    if (!reachable) {
      reachable = buildReachableNodeIds(referencingNode, ctx);
      ctx.reachableCache.set(referencingNode.id, reachable);
    }
    if (!reachable.has(nodeId)) {
      return false; // still on the canvas, but no longer connected upstream
    }
  }

  // Dotted sub-paths resolve dynamically on the backend — only the root output
  // key is checked, and only when the node declares outputs at all (e.g.
  // Message exposes outputs on the backend without declaring them here).
  const outputs = getNodeOutputs(targetNode);
  if (!isEmpty(outputs) && !(rootOutputKey in outputs)) {
    return false;
  }

  return true;
}

/**
 * References inside an Agent node's embedded tools/mcp params run in the
 * agent's own context, so they skip the upstream-reachability check. Tool
 * canvas nodes mirror those params and are not scanned at all.
 */
export function collectNodeReferenceIssues(
  node: RAGFlowNodeType,
  target: IssueTarget,
  ctx: ReferenceValidationContext,
): CanvasIssue[] {
  const label = node.data?.label;
  const form = node.data?.form;
  if (!isPlainObject(form) || label === Operator.Tool) {
    return [];
  }

  const skippedKeys = SkippedFormKeys;

  let strictTexts: string[];
  let relaxedTexts: string[] = [];
  if (label === Operator.Agent) {
    const { tools, mcp, ...ownForm } = form;
    strictTexts = collectFormStrings(ownForm, skippedKeys);
    relaxedTexts = collectStrings({ tools, mcp });
  } else if (
    label === Operator.Loop &&
    Array.isArray(form.loop_termination_condition)
  ) {
    // Saved unary conditions may retain a comparison value hidden by the editor.
    strictTexts = collectFormStrings(
      {
        ...form,
        loop_termination_condition: form.loop_termination_condition.map(
          (row) =>
            LoopUnaryOperators.includes(row?.operator)
              ? { ...row, value: undefined }
              : row,
        ),
      },
      skippedKeys,
    );
  } else {
    strictTexts = collectFormStrings(form, skippedKeys);
  }

  const issues: CanvasIssue[] = [];
  const reported = new Set<string>();
  const pushIfInvalid = (reference: string, relaxedUpstream: boolean) => {
    if (
      !reported.has(reference) &&
      !isReferenceValid(reference, relaxedUpstream, node, ctx)
    ) {
      reported.add(reference);
      issues.push({
        ...target,
        type: CanvasIssueType.InvalidVariable,
        messageKey: 'flow.issueVariableInvalid',
        messageParams: { variable: reference },
      });
    }
  };

  for (const text of strictTexts) {
    for (const reference of extractReferencesFromText(text)) {
      pushIfInvalid(reference, false);
    }
  }
  for (const text of relaxedTexts) {
    for (const reference of extractReferencesFromText(text)) {
      pushIfInvalid(reference, true);
    }
  }
  return issues;
}
