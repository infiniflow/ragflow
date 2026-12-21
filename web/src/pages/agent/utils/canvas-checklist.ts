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

import { Operator, RetrievalFrom } from '@/constants/agent';
import { RAGFlowNodeType } from '@/interfaces/database/agent';
import { filterAllUpstreamNodeIds, getNodeOutputs } from '@/utils/canvas-util';
import { Edge } from '@xyflow/react';
import { isEmpty, isPlainObject } from 'lodash';
import { BeginId, NodeHandleId, VariableRegex } from '../constant';
import { FormSchema as ExeSQLFormSchema } from '../form/exesql-form/use-submit-form';
import { FormSchema as ParserFormSchema } from '../form/parser-form/schema';
import { FormSchema as VariableAssignerFormSchema } from '../form/variable-assigner-form/schema';
import { isEmptyMessageContent } from '../utils';
import { isExaOperator, isExaToolRecord } from './exa-tool-name';
import { isOctenOperator } from './octen-tool-name';
import { isOneCLIOperator, isOneCLIToolRecord } from './onecli-tool-name';
import { isTinyFishOperator } from './tinyfish-tool-name';
import { embeddedToolName, isPerplexityOperator } from './perplexity-tool-name';

/**
 * Canvas checklist issue collection. Pure functions fed by `useCanvasChecklist`:
 * everything graph-derived (orphan steps, dangling variable references, missing
 * required fields) is computed synchronously from nodes/edges, while external
 * resources (memories, models, datasets, compilation template groups) arrive as
 * ready-made Sets — `undefined` means "lookup not settled yet" and skips that
 * check so a slow request never produces false issues.
 */

export enum CanvasIssueType {
  InvalidVariable = 'invalidVariable',
  MissingRequired = 'missingRequired',
  Orphan = 'orphan',
}

export type CanvasIssue = {
  nodeId: string;
  toolId?: string;
  nodeName: string;
  operatorLabel: string;
  type: CanvasIssueType;
  messageKey: string;
  messageParams?: Record<string, string>;
  blocksRun?: boolean;
};

export type CanvasChecklistInputs = {
  nodes: RAGFlowNodeType[];
  edges: Edge[];
  editedNodeFormIds: string[];
  memoryIds?: Set<string>;
  modelValidIds?: Set<string>;
  categorizeModelValidIds?: Set<string>;
  scoringModelValidIds?: Set<string>;
  staleDatasetIds?: Set<string>;
  compilationTemplateGroupIds?: Set<string>;
  variables?: Record<string, any>;
};

type IssueTarget = Pick<
  CanvasIssue,
  'nodeId' | 'toolId' | 'nodeName' | 'operatorLabel'
>;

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

// Structural nodes that legitimately have no edges.
const OrphanExemptOperators: string[] = [
  Operator.Begin,
  Operator.Note,
  Operator.Placeholder,
  Operator.IterationStart,
  Operator.LoopStart,
  Operator.ExitLoop,
];

// Tools whose API key is required by the service, on the canvas and inside an
// agent's tool list alike — an empty key always fails at run time.
const ApiKeyRequiredOperators: string[] = [
  Operator.PerplexitySearch,
  Operator.SofyaSearch,
  Operator.Search1APISearch,
  Operator.SearchApiSearch,
  Operator.SpecStreamSearch,
  Operator.SpecStreamExtract,
];

function isApiKeyRequiredOperator(value: unknown): boolean {
  if (typeof value !== 'string') {
    return false;
  }
  return (
    ApiKeyRequiredOperators.includes(value) ||
    isPerplexityOperator(value) ||
    isExaOperator(value) ||
    isOctenOperator(value) ||
    isTinyFishOperator(value) ||
    isOneCLIOperator(value)
  );
}

// The tool constructors trim the key, so whitespace alone is a missing key.
function isBlankApiKey(value: unknown): boolean {
  return typeof value !== 'string' || !value.trim();
}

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

type ReferenceValidationContext = {
  nodeMap: Map<string, RAGFlowNodeType>;
  childIdsByParent: Map<string, string[]>;
  edges: Edge[];
  beginInputKeys: Set<string>;
  // Webhook-mode Begin declares its request schema as flat dotted output
  // keys (`body.product_id`, `headers.x`), not as inputs.
  beginOutputKeys: string[];
  variables?: Record<string, any>;
  reachableCache: Map<string, Set<string>>;
};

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
    if (ctx.beginInputKeys.has(rootOutputKey)) {
      return true;
    }
    const path = reference.slice(atIndex + 1);
    return ctx.beginOutputKeys.some(
      (key) =>
        path === key ||
        path.startsWith(`${key}.`) ||
        key.startsWith(`${path}.`),
    );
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
function collectNodeReferenceIssues(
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
function collectRetrievalBindingIssues(
  params: Record<string, any> | undefined,
  target: IssueTarget,
  inputs: Pick<CanvasChecklistInputs, 'memoryIds' | 'staleDatasetIds'>,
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

function collectSearchFilterIssues(
  params: Record<string, any> | undefined,
  target: IssueTarget,
): CanvasIssue[] {
  const incomplete = [
    'include_domains',
    'exclude_domains',
    'site_include',
    'site_exclude',
    'country_include',
    'language_include',
  ].some(
    (field) =>
      Array.isArray(params?.[field]) &&
      params[field].some(
        (value: unknown) => typeof value !== 'string' || !value.trim(),
      ),
  );
  return incomplete
    ? [
        {
          ...target,
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.nodeFormInvalid',
          blocksRun: true,
        },
      ]
    : [];
}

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
  const nodeMap = new Map(nodes.map((x) => [x.id, x]));
  // References always use `begin@key` even when the Begin node's id is a
  // legacy one (`begin:0`), so look the node up by label. The pipeline
  // (dataflow) canvas names its entry node `File` instead of `Begin` — same
  // structural anchor, different label.
  // A memory pipeline has no File: its entry node is MemoryMessage, which
  // publishes the conversation instead of resolving a document.
  const beginNode = nodes.find(
    (x) =>
      x.data?.label === Operator.Begin ||
      x.data?.label === Operator.File ||
      x.data?.label === Operator.MemoryMessage,
  );
  const beginInputKeys = new Set(
    Object.keys(beginNode?.data?.form?.inputs ?? {}),
  );
  const beginOutputKeys = Object.keys(beginNode?.data?.form?.outputs ?? {});
  const connectedNodeIds = new Set<string>();
  for (const edge of edges) {
    connectedNodeIds.add(edge.source);
    connectedNodeIds.add(edge.target);
  }

  // Orphan = outside the Begin node's connected component. Edges alone are not
  // enough: a group of nodes wired to each other (e.g. Agent -> Agent_1) has
  // incident edges yet is unreachable from Begin. Iteration/Loop children are
  // only linked to their container by `parentId` — outer edges terminate at the
  // container — so containment counts as connectivity too. The graph is walked
  // undirected: any component detached from Begin, single node or a group, is
  // orphan regardless of edge direction. The anchor itself is always part of
  // its own component, so it keeps the edges-only rule: an entry node with no
  // edges at all (an empty pipeline) is still flagged.
  const neighbors = new Map<string, string[]>();
  const link = (a?: string, b?: string) => {
    if (!a || !b || a === b) {
      return;
    }
    if (!neighbors.has(a)) {
      neighbors.set(a, []);
    }
    neighbors.get(a)!.push(b);
    if (!neighbors.has(b)) {
      neighbors.set(b, []);
    }
    neighbors.get(b)!.push(a);
  };
  for (const edge of edges) {
    link(edge.source, edge.target);
  }
  for (const node of nodes) {
    link(node.id, node.parentId);
  }
  let beginComponentIds: Set<string> | undefined;
  if (beginNode) {
    beginComponentIds = new Set([beginNode.id]);
    const stack = [beginNode.id];
    while (stack.length) {
      const current = stack.pop()!;
      for (const next of neighbors.get(current) ?? []) {
        if (!beginComponentIds.has(next)) {
          beginComponentIds.add(next);
          stack.push(next);
        }
      }
    }
  }

  const ctx: ReferenceValidationContext = {
    nodeMap,
    childIdsByParent: new Map(),
    edges,
    beginInputKeys,
    beginOutputKeys,
    variables,
    reachableCache: new Map(),
  };
  for (const node of nodes) {
    if (node.parentId) {
      const childIds = ctx.childIdsByParent.get(node.parentId) ?? [];
      childIds.push(node.id);
      ctx.childIdsByParent.set(node.parentId, childIds);
    }
  }

  const issues: CanvasIssue[] = [];

  for (const node of nodes) {
    const label = node.data?.label;
    const form = node.data?.form;
    const target: IssueTarget = {
      nodeId: node.id,
      nodeName: node.data?.name ?? node.id,
      operatorLabel: label ?? '',
    };

    const orphan =
      beginComponentIds && node.id !== beginNode?.id
        ? !beginComponentIds.has(node.id)
        : !connectedNodeIds.has(node.id);
    if (label && !OrphanExemptOperators.includes(label) && orphan) {
      issues.push({
        ...target,
        type: CanvasIssueType.Orphan,
        messageKey: 'flow.issueNotConnected',
      });
    }

    if (
      label === Operator.Message &&
      isEmptyMessageContent(form && 'text' in form ? form.text : form?.content)
    ) {
      issues.push({
        ...target,
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.messageMsg',
        blocksRun: true,
      });
    }

    issues.push(...collectSearchFilterIssues(form, target));

    if (
      label === Operator.UserFillUp &&
      Object.values(form?.inputs ?? {}).some(
        (input: any) =>
          Array.isArray(input?.options) &&
          input.options.some(
            (option: unknown) => typeof option === 'string' && !option.trim(),
          ),
      )
    ) {
      issues.push({
        ...target,
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.inputOptionsIncomplete',
        blocksRun: true,
      });
    }

    if (label === Operator.DataOperations) {
      const blank = (value: unknown) =>
        value == null || (typeof value === 'string' && !value.trim());
      const incompleteKeys = ['select_keys', 'remove_keys'].some(
        (field) =>
          Array.isArray(form?.[field]) &&
          form[field].some((row: any) =>
            blank(typeof row === 'string' ? row : row?.name),
          ),
      );
      const requiredFields: Record<string, string[]> = {
        updates: ['key', 'value'],
        rename_keys: ['old_key', 'new_key'],
        filter_values: ['key', 'operator', 'value'],
      };
      const incompleteRows = Object.entries(requiredFields).some(
        ([field, required]) =>
          Array.isArray(form?.[field]) &&
          form[field].some((row: any) =>
            required.some((key) => blank(row?.[key])),
          ),
      );
      if (incompleteKeys || incompleteRows) {
        issues.push({
          ...target,
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.dataOperationsEntriesIncomplete',
          blocksRun: true,
        });
      }
    }

    if (label === Operator.Invoke && Array.isArray(form?.variables)) {
      const nonblank = (value: unknown) =>
        typeof value === 'string' && value.trim().length > 0;
      if (
        form.variables.some(
          (row: any) =>
            !nonblank(row?.key) ||
            (!nonblank(row?.ref) &&
              (row?.value == null ||
                (typeof row.value === 'string' && !nonblank(row.value)))),
        )
      ) {
        issues.push({
          ...target,
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.invokeVariablesIncomplete',
          blocksRun: true,
        });
      }
    }

    if (
      label === Operator.Loop &&
      (form?.loop_variables?.some(
        (row: Record<string, any>) => !row?.variable?.trim(),
      ) ||
        form?.loop_termination_condition?.some(
          (row: Record<string, any>) =>
            !row?.variable?.trim() ||
            !row?.operator?.trim() ||
            row.value == null ||
            (typeof row.value === 'string' && !row.value.trim()),
        ))
    ) {
      issues.push({
        ...target,
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.loopRowsIncomplete',
        blocksRun: true,
      });
    }

    if (
      label === Operator.Iteration &&
      Object.entries(form?.outputs ?? {}).some(
        ([name, output]) =>
          !name.trim() ||
          typeof (output as Record<string, unknown>)?.ref !== 'string' ||
          !(output as Record<string, string>).ref.trim(),
      )
    ) {
      issues.push({
        ...target,
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.iterationOutputsIncomplete',
        blocksRun: true,
      });
    }

    if (
      label === Operator.ExeSQL &&
      !ExeSQLFormSchema.safeParse(form).success
    ) {
      issues.push({
        ...target,
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.nodeFormInvalid',
        blocksRun: true,
      });
    }

    if (
      ['delimiters', 'children_delimiters'].some(
        (field) =>
          Array.isArray(form?.[field]) &&
          form[field].some((entry: unknown) => {
            const value =
              entry && typeof entry === 'object' && 'value' in entry
                ? entry.value
                : entry;
            return typeof value !== 'string' || value === '';
          }),
      )
    ) {
      issues.push({
        ...target,
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.nodeFormInvalid',
        blocksRun: true,
      });
    }

    if (
      label === Operator.VariableAggregator &&
      (!Array.isArray(form?.groups) ||
        form.groups.length === 0 ||
        form.groups.some(
          (group: any) =>
            typeof group?.group_name !== 'string' ||
            !group.group_name.trim() ||
            !Array.isArray(group.variables) ||
            group.variables.length === 0 ||
            group.variables.some((variable: any) => {
              const value =
                typeof variable === 'string' ? variable : variable?.value;
              return (
                typeof value !== 'string' || !value.replace(/[{}]/g, '').trim()
              );
            }),
        ))
    ) {
      issues.push({
        ...target,
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.aggregationIncomplete',
        blocksRun: true,
      });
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
          // Unregistered components may resolve by function name.
          const needsApiKey =
            isApiKeyRequiredOperator(embeddedToolName(tool)) ||
            isExaToolRecord(tool) ||
            isOneCLIToolRecord(tool);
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
          if (needsApiKey && isBlankApiKey(tool?.params?.api_key)) {
            issues.push({
              ...toolTarget,
              type: CanvasIssueType.MissingRequired,
              messageKey: 'flow.apiKeyMissing',
            });
          }
        }
      }
    }

    if (label === Operator.Extractor) {
      // Same always-on policy as the Agent model check: a template-created
      // pipeline ships an empty llm_id and must flag on load, not only after
      // edits.
      if (!form?.llm_id) {
        issues.push({
          ...target,
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.extractorModelMissing',
        });
      }
      // An extraction group switched on with nothing to extract (top_n < 1)
      // — or tags without a tag file — can be saved but would fail the Go
      // canvas build / silently skip at run time, so flag it here.
      if (form?.keywords?.enabled && !(Number(form?.keywords?.top_n) > 0)) {
        issues.push({
          ...target,
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.extractorKeywordsTopNMissing',
        });
      }
      if (form?.questions?.enabled && !(Number(form?.questions?.top_n) > 0)) {
        issues.push({
          ...target,
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.extractorQuestionsTopNMissing',
        });
      }
      if (form?.tags?.enabled) {
        if (!(Number(form?.tags?.top_n) > 0)) {
          issues.push({
            ...target,
            type: CanvasIssueType.MissingRequired,
            messageKey: 'flow.extractorTagsTopNMissing',
          });
        }
        if (!form?.tags?.tag_file_id) {
          issues.push({
            ...target,
            type: CanvasIssueType.MissingRequired,
            messageKey: 'flow.extractorTagFileMissing',
          });
        }
      }
    }

    if (label === Operator.Compiler) {
      // Same always-on policy as the Agent model check: an empty operator
      // must flag on load, not only after edits. A node is configured by any
      // one of its three selectors: a template group, a single template, or a
      // builtin compiler (which needs no user-created template at all).
      const groupId = form?.compilation_template_group_id;
      const hasDirectSelector = Boolean(
        form?.compilation_template_id?.trim() ||
        form?.builtin_compiler_id?.trim(),
      );
      if (!hasDirectSelector && !groupId?.trim()) {
        issues.push({
          ...target,
          type: CanvasIssueType.MissingRequired,
          messageKey: 'knowledgeConfiguration.compilationTemplateRequired',
          blocksRun: true,
        });
      } else if (
        !hasDirectSelector &&
        groupId &&
        compilationTemplateGroupIds &&
        !compilationTemplateGroupIds.has(groupId)
      ) {
        issues.push({
          ...target,
          type: CanvasIssueType.InvalidVariable,
          messageKey: 'knowledgeConfiguration.compilationTemplateUnavailable',
        });
      }
    }

    if (
      label === Operator.Parser &&
      editedNodeFormIds.includes(node.id) &&
      !ParserFormSchema.safeParse(form).success
    ) {
      issues.push({
        ...target,
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.nodeFormInvalid',
      });
    }

    // The backend hard-fails a run on an empty variable/operator and reports
    // per-item errors for an empty parameter, so an incomplete row must be
    // caught before Run/Publish. Same edited-node gate as the Parser check.
    if (
      label === Operator.VariableAssigner &&
      editedNodeFormIds.includes(node.id) &&
      !VariableAssignerFormSchema.safeParse(form).success
    ) {
      issues.push({
        ...target,
        type: CanvasIssueType.MissingRequired,
        messageKey: 'flow.nodeFormInvalid',
      });
    }

    if (
      label === Operator.Message &&
      memoryIds &&
      Array.isArray(form?.memory_ids) &&
      form.memory_ids.some((id: string) => !memoryIds.has(id))
    ) {
      issues.push({
        ...target,
        type: CanvasIssueType.InvalidVariable,
        messageKey: 'flow.memoryUnavailable',
      });
    }

    const validModelIds =
      label === Operator.Categorize
        ? (categorizeModelValidIds ?? modelValidIds)
        : label === Operator.ScoredSwitch
          ? scoringModelValidIds
          : modelValidIds;
    if (
      validModelIds &&
      typeof (form?.model_id ?? form?.llm_id) === 'string' &&
      (form?.model_id ?? form?.llm_id) &&
      !validModelIds.has(form?.model_id ?? form?.llm_id)
    ) {
      issues.push({
        ...target,
        type: CanvasIssueType.InvalidVariable,
        messageKey: 'common.modelUnavailable',
        blocksRun: label === Operator.Agent,
      });
    }

    issues.push(...collectNodeReferenceIssues(node, target, ctx));
  }

  return issues;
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
