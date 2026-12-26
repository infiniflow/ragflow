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

import {
  chunkerImageValues,
  withPipelineImageDefaults,
} from '@/components/chunker-image-schema';
import { applyExtractorDefinition } from '@/ee/utils/extractor-params-private';
import { Operator } from '@/constants/agent';
import { additionalParserGlobalOptions } from '@/ee/utils/parser-global-options';
import {
  DSL,
  DSLComponents,
  RAGFlowNodeType,
} from '@/interfaces/database/agent';
import {
  getInitialExtractorValues,
  initialCompilationValues,
  initialExtractorValues,
  initialGeneralChunkerValues,
  initialParserValues,
  initialTableChunkerValues,
  initialTitleChunkerValues,
  initialTokenChunkerValues,
  initialTokenizerValues,
} from '@/pages/agent/constant/pipeline';
import {
  normalizeTokenChunkerFormValues,
  transformCompilationParams,
  transformExtractorParams,
  transformGeneralChunkerParams,
  transformParserParams,
  transformTitleChunkerParams,
  transformTokenChunkerParams,
} from '@/pages/agent/utils';
import { cloneDeep, isEmpty, isPlainObject, omit } from 'lodash';

export const FileNodeId = 'File';

export function getOperatorType(
  operatorId: string,
  components?: DSLComponents,
): Operator {
  return (components?.[operatorId]?.obj?.component_name ||
    operatorId.split(':')[0] ||
    operatorId) as Operator;
}

// The dataset-level metadata group stored at parser_config.metadata. The group
// is shaped {enabled, metadata, built_in_metadata}; the boolean enabled flag
// and the built_in_metadata array identify it among other values.
function isDatasetMetadataGroup(value: any): boolean {
  return (
    typeof value === 'object' &&
    value !== null &&
    !Array.isArray(value) &&
    typeof value.enabled === 'boolean' &&
    Array.isArray(value.built_in_metadata)
  );
}

export function transformParserConfigSetups(
  setups: Record<string, any> | undefined,
): any[] {
  if (!setups || typeof setups !== 'object') {
    return [];
  }

  // parser_config entries saved by the Python-era frontend (or derived from
  // a Python canvas) nest the per-family setups under a "setups" key; the Go
  // shape lists file families at the top level. Lift the nested group —
  // top-level families win — and drop the non-family protocol keys so they
  // never render as a bogus file format. The vision options
  // (enable_vision_enhancement / vlm) are global params-level keys, not
  // families, so they are dropped here too (the caller lifts them back onto
  // the form's top level).
  let source = setups;
  const nested = source.setups;
  if (nested && typeof nested === 'object' && !Array.isArray(nested)) {
    source = { ...nested, ...omit(source, ['setups']) };
  }

  return Object.entries(
    omit(source, [
      'outputs',
      'allowed_output_format',
      'enable_vision_enhancement',
      'vlm',
      ...Object.keys(additionalParserGlobalOptions.shape),
    ]),
  )
    .filter(([, config]) => typeof config === 'object')
    .map(([fileFormat, config]) => {
      const { pages, ...rest } = (config ?? {}) as Record<string, any>;
      const normalizedPages = Array.isArray(pages)
        ? pages.map(([from, to]: [number, number]) => ({ from, to }))
        : pages;
      return {
        fileFormat,
        ...rest,
        ...(normalizedPages !== undefined ? { pages: normalizedPages } : {}),
      } as Record<string, any>;
    })
    .sort((a, b) => (a.order_index ?? Infinity) - (b.order_index ?? Infinity));
}

function transformLevelsToRules(
  levels: any[],
): Array<{ levels: Array<{ expression: string }> }> {
  if (!Array.isArray(levels)) return [];
  return levels
    .map((levelGroup) => {
      if (Array.isArray(levelGroup)) {
        const filteredExpressions = levelGroup.filter(
          (expr: string) => expr && expr.trim() !== '',
        );
        if (filteredExpressions.length === 0) return null;
        return {
          levels: filteredExpressions.map((expression: string) => ({
            expression,
          })),
        };
      }
      return { levels: [{ expression: '' }] };
    })
    .filter((rule) => rule !== null);
}

/**
 * Converts Extractor config from API/DSL format to form format: flattens the
 * DSL prompts array into the form's single field and normalizes the nested
 * per-feature groups the extractor schema reads (schema.ExtractorParam).
 * Legacy flat keys (auto_keywords, keywords_sys_prompt, enable_summary, ...)
 * are accepted as read fallbacks and never re-emitted.
 *
 * DSL:  { prompts: [{ content: "text", role: "user" }] }
 * Form: { prompts: "text" }
 */
export function transformExtractorConfigToForm(
  config: Record<string, any> | undefined,
): Record<string, any> {
  if (!config) return {};

  const result = { ...config };
  if (Array.isArray(config.prompts) && config.prompts.length > 0) {
    result.prompts = config.prompts[0]?.content ?? '';
  }

  const isSummaryEnabled =
    config.summary?.enabled !== undefined
      ? Boolean(config.summary?.enabled)
      : config.enable_summary === 1 || config.enable_summary === true;

  // The metadata group is stored under "metadata" — the shape the Go
  // Extractor reads (schema.ExtractorParam). Accept two historical shapes:
  // the transitional "metadata_config" key, and legacy flat nodes carrying
  // enable_metadata + metadata[] + built_in_metadata[] (flat "metadata" is
  // an array there, which distinguishes it from the group object).
  const metadataGroup =
    config.metadata !== undefined && !Array.isArray(config.metadata)
      ? config.metadata
      : config.metadata_config;

  const isMetadataEnabled =
    metadataGroup?.enabled !== undefined
      ? Boolean(metadataGroup.enabled)
      : config.enable_metadata === 1 || config.enable_metadata === true;

  // The enabled switch is authoritative when the group carries it; legacy
  // configs without it derive enabled from top_n > 0, matching the Go
  // extractor's resolveExtractToggle.
  const keywordsTopN =
    config.keywords?.top_n ??
    config.auto_keywords ??
    initialExtractorValues.keywords.top_n;
  const questionsTopN =
    config.questions?.top_n ??
    config.auto_questions ??
    initialExtractorValues.questions.top_n;
  const tagsTopN =
    config.tags?.top_n ?? config.auto_tags ?? initialExtractorValues.tags.top_n;

  result.keywords = {
    enabled:
      config.keywords?.enabled !== undefined
        ? Boolean(config.keywords.enabled)
        : keywordsTopN > 0,
    top_n: keywordsTopN,
    system_prompt:
      config.keywords?.system_prompt ?? config.keywords_sys_prompt ?? '',
  };
  result.questions = {
    enabled:
      config.questions?.enabled !== undefined
        ? Boolean(config.questions.enabled)
        : questionsTopN > 0,
    top_n: questionsTopN,
    system_prompt:
      config.questions?.system_prompt ?? config.questions_sys_prompt ?? '',
  };
  result.tags = {
    enabled:
      config.tags?.enabled !== undefined
        ? Boolean(config.tags.enabled)
        : tagsTopN > 0,
    top_n: tagsTopN,
    tag_file_id: config.tags?.tag_file_id ?? config.tag_file_id ?? '',
  };
  result.summary = {
    enabled: isSummaryEnabled,
    system_prompt: config.summary?.system_prompt ?? config.sys_prompt ?? '',
  };

  result.metadata = {
    enabled: isMetadataEnabled,
    metadata:
      metadataGroup?.metadata ??
      (Array.isArray(config.metadata) ? config.metadata : []),
    built_in_metadata:
      metadataGroup?.built_in_metadata ?? config.built_in_metadata ?? [],
  };
  // Drop the historical keys so they don't linger in form state and get
  // re-emitted into the DSL on save — the extractor only reads the group.
  delete result.metadata_config;
  delete result.enable_metadata;
  delete result.built_in_metadata;

  return result;
}

/**
 * Converts TokenChunker config from API/DSL format to form format.
 * DSL:  { delimiters: ["\n"], overlapped_percent: 0.1, table_context_size: 10, image_context_size: 20 }
 * Form: { delimiters: [{ value: "\n" }], overlapped_percent: 10, table_context_size: 10, image_context_size: 20, enable_children: false }
 */
function tokenChunkerFormFields(
  config: Record<string, any> | undefined,
): Record<string, any> {
  if (!config) return {};

  const result = { ...config };

  // Convert string array delimiters to object arrays. The legacy re-seed and
  // mode normalization happen in normalizeTokenChunkerFormValues below, which
  // still sees the raw delimiter_mode.
  if (Array.isArray(config.delimiters)) {
    result.delimiters = config.delimiters.map((d: string) => ({ value: d }));
  }
  if (Array.isArray(config.children_delimiters)) {
    result.children_delimiters = config.children_delimiters.map(
      (d: string) => ({ value: d }),
    );
  }

  // Convert overlapped_percent from 0-1 scale to 0-100 scale
  if (typeof config.overlapped_percent === 'number') {
    result.overlapped_percent = Math.round(config.overlapped_percent * 100);
  }

  return result;
}

function transformTokenChunkerConfigToForm(
  config: Record<string, any> | undefined,
  { seedLegacyDelimiter = true } = {},
): Record<string, any> {
  return config
    ? normalizeTokenChunkerFormValues(tokenChunkerFormFields(config), {
        seedLegacyDelimiter,
      })
    : {};
}

function transformGeneralChunkerConfigToForm(
  config: Record<string, any> | undefined,
): Record<string, any> {
  // The general chunker never had the legacy 'token_size' tab, so an empty
  // saved list is always a deliberate choice — skip the legacy re-seed.
  const result = transformTokenChunkerConfigToForm(config, {
    seedLegacyDelimiter: false,
  });
  delete result.delimiter_mode;
  return result;
}

/**
 * Converts TitleChunker config from API/DSL format to form format.
 * DSL:  { method: "hierarchy", hierarchy: "3", levels: [...], chunk_token_cap, include_heading_content, root_chunk_as_heading }
 * Form: { method, hierarchyHierarchy, hierarchyGroup, hierarchyChunkTokenCap, groupChunkTokenCap, include_heading_content, root_chunk_as_heading, hierarchyRules, groupRules }
 */
function transformTitleChunkerConfigToForm(
  config: Record<string, any> | undefined,
): Record<string, any> {
  if (!config) return {};

  const result = { ...config };
  const method = config.method ?? 'hierarchy';

  // Convert legacy `hierarchy` (single field) to split fields
  let hierarchy = config.hierarchy;
  if (typeof hierarchy === 'number') {
    hierarchy = String(hierarchy);
  }

  if (method === 'hierarchy') {
    result.hierarchyHierarchy = config.hierarchyHierarchy || hierarchy || '3';
    result.hierarchyGroup = config.hierarchyGroup || '0';
  } else {
    result.hierarchyHierarchy = config.hierarchyHierarchy || hierarchy || '3';
    result.hierarchyGroup = config.hierarchyGroup || hierarchy || '0';
  }

  // Convert `levels` to `hierarchyRules`/`groupRules`
  if (config.levels && Array.isArray(config.levels) && !config.hierarchyRules) {
    result.hierarchyRules = transformLevelsToRules(config.levels);
  }
  if (config.levels && Array.isArray(config.levels) && !config.groupRules) {
    result.groupRules = transformLevelsToRules(config.levels);
  }

  // Split the backend-facing shared `chunk_token_cap` into the per-method
  // fields the form edits (mirroring the rules/hierarchy split above).
  if (config.chunk_token_cap !== undefined) {
    if (result.hierarchyChunkTokenCap === undefined) {
      result.hierarchyChunkTokenCap = config.chunk_token_cap;
    }
    if (result.groupChunkTokenCap === undefined) {
      result.groupChunkTokenCap = config.chunk_token_cap;
    }
  }

  // Clean up DSL-only fields
  delete result.hierarchy;
  delete result.levels;
  delete result.rules;
  delete result.chunk_token_cap;

  return result;
}

/**
 * Tokenizer is a passthrough — both API and form formats are identical.
 */
function transformTokenizerConfigToForm(
  config: Record<string, any> | undefined,
): Record<string, any> {
  return config ?? {};
}

/**
 * Dispatches reverse transform by operator type.
 * Converts DSL-format config to form-format config.
 */
export function transformApiConfigToForm(
  operatorType: string,
  config: Record<string, any> | undefined,
): Record<string, any> {
  switch (operatorType) {
    case Operator.Parser: {
      const additional = additionalParserGlobalOptions.safeParse(config ?? {});
      // Lift the global vision options back onto the form's top level; omit
      // them when absent so an explicit undefined cannot clobber template or
      // default baselines downstream (Object.assign/spread copies undefined).
      return {
        setups: transformParserConfigSetups(config),
        ...(config?.enable_vision_enhancement !== undefined
          ? { enable_vision_enhancement: config.enable_vision_enhancement }
          : {}),
        ...(config?.vlm !== undefined ? { vlm: config.vlm } : {}),
        ...(additional.success ? additional.data : {}),
      };
    }
    case Operator.Extractor:
      return transformExtractorConfigToForm(config);
    case Operator.Tokenizer:
      return transformTokenizerConfigToForm(config);
    case Operator.TokenChunker:
      return transformTokenChunkerConfigToForm(config);
    case Operator.GeneralChunker:
      return transformGeneralChunkerConfigToForm(config);
    case Operator.TitleChunker:
    case Operator.ManualChunker:
      return transformTitleChunkerConfigToForm(config);
    default:
      return config ?? {};
  }
}

/**
 * Converts a saved parser_config (API format, keyed by operator id) to the
 * form format used by the operator tabs. Configs without pipeline keys
 * (built-in parse type) are returned as-is.
 *
 * The dataset-level metadata group is authoritative for Extractor nodes,
 * mirroring buildOperatorNode, so the values seeded into the outer form match
 * what the operator tabs initialize from.
 */
export function transformSavedParserConfigToForm(
  parserConfig?: Record<string, any>,
  components?: DSLComponents,
): Record<string, any> | undefined {
  if (
    !parserConfig ||
    typeof parserConfig !== 'object' ||
    Array.isArray(parserConfig) ||
    !Object.keys(parserConfig).some((key) => key.includes(':'))
  ) {
    return parserConfig;
  }

  const formParserConfig: Record<string, any> = {};
  for (const [operatorId, config] of Object.entries(parserConfig)) {
    const operatorType = getOperatorType(operatorId, components);
    if (operatorType === Operator.Extractor && !isPlainObject(config)) continue;
    const apiConfig =
      operatorType === Operator.Extractor &&
      isDatasetMetadataGroup(parserConfig.metadata)
        ? { ...config, metadata: parserConfig.metadata }
        : (config as Record<string, any>);
    formParserConfig[operatorId] = transformApiConfigToForm(
      operatorType,
      apiConfig,
    );
  }
  return formParserConfig;
}

/**
 * Dispatches forward transform by operator type.
 * Converts form-format config to DSL format for saving.
 */
export function transformFormConfigToApi(
  operatorType: string,
  config: Record<string, any> | undefined,
): Record<string, any> {
  if (!config) return {};

  switch (operatorType) {
    case Operator.Parser:
      return transformParserParams(config as any);
    case Operator.Extractor:
      return transformExtractorParams(config as any);
    case Operator.Compiler:
      return transformCompilationParams(config as Record<string, any>);
    case Operator.Tokenizer:
      return config; // passthrough for Tokenizer
    case Operator.TokenChunker:
      return transformTokenChunkerParams(config as any);
    case Operator.GeneralChunker:
      return transformGeneralChunkerParams(config as any);
    case Operator.TableChunker:
      return omit(config, ['outputs']);
    case Operator.TitleChunker:
      return transformTitleChunkerParams(config as any);
    case Operator.ManualChunker:
      // These fields are UI-only for the title chunker and are not read by
      // the backend ManualChunker component (manual.go pins method=group,
      // ignores the token cap).
      return transformTitleChunkerParams(
        omit(config, [
          'include_heading_content',
          'chunk_token_cap',
          'hierarchyChunkTokenCap',
          'groupChunkTokenCap',
        ]) as any,
      );
    default:
      return config;
  }
}

export function normalizeOperatorForm(
  operatorId: string,
  rawForm: Record<string, any> | undefined,
): Record<string, any> {
  const operatorType = getOperatorType(operatorId);

  switch (operatorType) {
    case Operator.Parser: {
      return {
        ...cloneDeep(initialParserValues),
        ...rawForm,
        setups: rawForm?.setups?.length
          ? rawForm.setups
          : cloneDeep(initialParserValues.setups),
      };
    }
    case Operator.TitleChunker:
    case Operator.ManualChunker:
      return {
        ...cloneDeep(initialTitleChunkerValues),
        ...rawForm,
      };
    case Operator.TokenChunker:
      return {
        ...cloneDeep(initialTokenChunkerValues),
        ...(rawForm ? normalizeTokenChunkerFormValues(rawForm) : {}),
      };
    case Operator.GeneralChunker:
      return {
        ...cloneDeep(initialGeneralChunkerValues),
        ...rawForm,
      };
    case Operator.TableChunker:
      return {
        ...cloneDeep(initialTableChunkerValues),
        ...rawForm,
      };
    case Operator.Extractor:
      return {
        ...cloneDeep(getInitialExtractorValues()),
        ...rawForm,
      };
    case Operator.Compiler:
      return {
        ...cloneDeep(initialCompilationValues),
        ...rawForm,
      };
    case Operator.Tokenizer:
      return {
        ...cloneDeep(initialTokenizerValues),
        ...rawForm,
      };
    default:
      return rawForm ?? {};
  }
}

function mergeParserSetups(
  baselineSetups: Record<string, any>[],
  overrideSetups: Record<string, any>[] | undefined,
): Record<string, any>[] {
  if (!Array.isArray(overrideSetups) || overrideSetups.length === 0) {
    return baselineSetups;
  }
  const overridesByFormat = new Map<string, Record<string, any>>();
  for (const setup of overrideSetups) {
    if (typeof setup?.fileFormat === 'string' && setup.fileFormat) {
      overridesByFormat.set(setup.fileFormat, setup);
    }
  }
  if (overridesByFormat.size === 0) {
    return baselineSetups;
  }
  // Keep every baseline fileFormat so sparse configs never hide template
  // formats, while letting a present override stand whole so cleared optional
  // fields (e.g. mineru_lang or pages) are not resurrected from baseline.
  return baselineSetups.map(
    (baseSetup) => overridesByFormat.get(baseSetup.fileFormat) ?? baseSetup,
  );
}

// A DSL-built Parser node may carry a resolved vision model (the tenant default,
// filled before the form mounts). An empty saved model means "use the workspace
// default", so it must not mask that resolved model in the form.
export function mergePipelineOperatorForm(
  operatorId: string,
  nodeForm: Record<string, any> | undefined,
  values: Record<string, any>,
): Record<string, any> {
  const operatorType = getOperatorType(operatorId);
  if (operatorType === Operator.Extractor) {
    return normalizeOperatorForm(
      operatorId,
      applyExtractorDefinition(values, nodeForm),
    );
  }
  const hasExplicitSetups =
    Array.isArray(values.setups) && values.setups.length > 0;
  const nextValues =
    operatorType === Operator.Parser &&
    !hasExplicitSetups &&
    Array.isArray(nodeForm?.setups) &&
    nodeForm.setups.length > 0
      ? {
          ...values,
          setups: nodeForm.setups,
        }
      : values;
  const merged = normalizeOperatorForm(operatorId, {
    ...chunkerImageValues(nodeForm ?? {}),
    ...nextValues,
  });
  if (operatorType !== Operator.Parser) {
    return merged;
  }
  const nodeModel = nodeForm?.vlm?.llm_id;
  if (!nodeModel || merged?.vlm?.llm_id) {
    return merged;
  }
  return {
    ...merged,
    vlm: { ...merged.vlm, llm_id: nodeModel },
  };
}

export function buildOperatorNode(
  dslNode: RAGFlowNodeType,
  pipelineParserConfig: Record<string, any> = {},
  components: DSLComponents = {},
): RAGFlowNodeType {
  const operatorId = dslNode.id;
  const operatorType = getOperatorType(operatorId, components);

  // Template parameters live in dsl.components[id].obj.params; the older canvas
  // snapshots also mirror them onto the node at data.form. Both are read so a
  // builtin template's node selection (e.g. the Compiler's
  // builtin_compiler_id) is not lost when only the components carry it.
  const componentParams =
    components?.[operatorId]?.obj?.params ??
    (
      components?.[operatorId] as
        | { params?: Record<string, unknown> }
        | undefined
    )?.params;

  const rawForm = {
    ...transformApiConfigToForm(operatorType, componentParams),
    ...dslNode.data?.form, // node-local defaults (form format)
  };

  if (!isEmpty(pipelineParserConfig)) {
    let apiConfig = pipelineParserConfig[operatorId];
    // Dataset-level auto-metadata lives at parser_config.metadata; the
    // backend preserves that object and re-scopes it into every Extractor
    // node on write, so it is the authoritative source for the metadata
    // toggle's initial state — prefer it over a possibly stale per-node copy.
    if (
      operatorType === Operator.Extractor &&
      isDatasetMetadataGroup(pipelineParserConfig.metadata)
    ) {
      apiConfig = {
        ...apiConfig,
        metadata: pipelineParserConfig.metadata,
      };
    }
    if (apiConfig !== undefined) {
      // user overrides from API (now also form format)
      // Normalize after merging so sparse overrides inherit the template's windows and delimiters.
      const converted =
        operatorType === Operator.TokenChunker
          ? tokenChunkerFormFields(apiConfig)
          : transformApiConfigToForm(operatorType, apiConfig);
      if (
        operatorType === Operator.Parser &&
        Array.isArray(rawForm.setups) &&
        rawForm.setups.length > 0
      ) {
        Object.assign(rawForm, converted, {
          setups: mergeParserSetups(rawForm.setups, converted.setups),
        });
      } else {
        Object.assign(rawForm, converted);
      }
    }
  }

  return {
    ...dslNode,
    id: '',
    data: {
      ...dslNode.data,
      label: operatorType,
      operatorId,
      form: normalizeOperatorForm(
        operatorType,
        operatorType === Operator.Extractor
          ? applyExtractorDefinition(
              rawForm,
              components?.[operatorId]?.obj?.params,
            )
          : rawForm,
      ),
    },
  };
}

export function buildPipelineOperatorNodes(
  dsl?: DSL,
  pipelineParserConfig: Record<string, any> = {},
): RAGFlowNodeType[] {
  if (!dsl?.graph?.nodes || !dsl?.graph?.edges) {
    return [];
  }

  const { nodes, edges } = dsl.graph;
  // Build source → target map from edges (pipeline is linear)
  const sourceToTarget = new Map<string, string>();
  for (const edge of edges) {
    sourceToTarget.set(edge.source, edge.target);
  }

  // Follow the chain from its root, collecting node IDs in order. Dataset
  // pipelines start at File; other families (memory pipelines) start at their
  // own entry node, so the root is "the node no edge points at", with File
  // preferred when present.
  const incoming = new Set(dsl.graph.edges.map((edge) => edge.target));
  const roots = dsl.graph.nodes
    .map((node) => node.id)
    .filter((id) => !incoming.has(id));
  const orderedIds: string[] = [];
  const visited = new Set<string>();
  let currentId: string | undefined = roots.includes(FileNodeId)
    ? FileNodeId
    : roots[0];
  while (currentId && !visited.has(currentId)) {
    visited.add(currentId);
    orderedIds.push(currentId);
    currentId = sourceToTarget.get(currentId);
  }

  // Build a lookup from node ID → node
  const nodeById = new Map<string, RAGFlowNodeType>();
  for (const node of nodes) {
    nodeById.set(node.id, node);
  }

  // Map ordered IDs to nodes, excluding the entry nodes: they carry no operator
  // form. File starts a document pipeline, MemoryMessage a memory pipeline.
  const orderedNodes = orderedIds
    .filter(
      (id) =>
        id !== FileNodeId && getOperatorType(id) !== Operator.MemoryMessage,
    )
    .map((id) => nodeById.get(id))
    .filter((node): node is RAGFlowNodeType => node !== undefined)
    .map((node) =>
      buildOperatorNode(node, pipelineParserConfig, dsl.components),
    );
  return withPipelineImageDefaults(orderedNodes);
}

/**
 * Builds a parser_config record from operator nodes, keyed by operatorId.
 * Each entry is the node's merged form (DSL template defaults + overrides),
 * i.e. exactly what the operator tabs display.
 */
export function buildParserConfigFromNodes(
  operatorNodes: RAGFlowNodeType[],
): Record<string, any> {
  return Object.fromEntries(
    operatorNodes.map((node) => [
      (node.data as Record<string, any>)?.operatorId || node.data?.label || '',
      node.data?.form ?? {},
    ]),
  );
}

/**
 * Converts a whole operator-keyed config from the form's shape to the API's.
 * Entries without a ":" are not operators (a flat key left over from an older
 * form) and are dropped, because the Go backend requires component-scoped keys.
 */
export function transformOperatorConfig(
  config: Record<string, any>,
  components?: DSLComponents,
): Record<string, any> {
  const transformed: Record<string, any> = {};
  for (const [operatorId, operatorConfig] of Object.entries(config)) {
    if (!operatorId.includes(':')) {
      continue;
    }
    transformed[operatorId] = transformFormConfigToApi(
      getOperatorType(operatorId, components),
      operatorConfig as Record<string, any>,
    );
  }
  return transformed;
}
