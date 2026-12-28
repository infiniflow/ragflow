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
  DSL,
  DSLComponents,
  GlobalVariableType,
  IAgentForm,
  ICategorizeForm,
  ISwitchForm,
  RAGFlowNodeType,
} from '@/interfaces/database/agent';
import { removeUselessFieldsFromValues } from '@/utils/form';
import { Edge, Node } from '@xyflow/react';
import curry from 'lodash/curry';
import omit from 'lodash/omit';
import { NodeHandleId, Operator, SwitchElseTo } from '../constant';
import { BeginQuery } from '../interface';
import {
  ScoredSwitchEscalateHandleId,
  showsScoredSwitchEscalateHandle,
} from '../scored-switch';
import {
  buildComponentDownstreamOrUpstream,
  filterTargetsBySourceHandleId,
  isBottomSubAgent,
} from './graph-edge';
import { generateSwitchHandleText } from './operator';
import { transformBeginParams } from './transform-begin-params';
import {
  transformGeneralChunkerParams,
  transformTitleChunkerParams,
  transformTokenChunkerParams,
} from './transform-chunker-params';
import {
  transformDataOperationsParams,
  transformExtractorParams,
} from './transform-llm-params';
import { transformParserParams } from './transform-parser-params';

function buildAgentExceptionGoto(edges: Edge[], nodeId: string) {
  const exceptionEdges = edges.filter(
    (x) =>
      x.source === nodeId && x.sourceHandle === NodeHandleId.AgentException,
  );

  return exceptionEdges.map((x) => x.target);
}

function buildAgentTools(edges: Edge[], nodes: Node[], nodeId: string) {
  const node = nodes.find((x) => x.id === nodeId);
  const params = { ...(node?.data.form ?? {}) };
  if (node && node.data.label === Operator.Agent) {
    const bottomSubAgentEdges = edges.filter(
      (x) => x.source === nodeId && x.sourceHandle === NodeHandleId.AgentBottom,
    );

    (params as IAgentForm).tools = (params as IAgentForm).tools.concat(
      bottomSubAgentEdges.map((x) => {
        const {
          params: formData,
          id,
          name,
        } = buildAgentTools(edges, nodes, x.target);

        return {
          component_name: Operator.Agent,
          id,
          name,
          params: { ...formData },
        };
      }),
    );
  }
  return { params, name: node?.data.name, id: node?.id } as {
    params: IAgentForm;
    name: string;
    id: string;
  };
}

type CategorizeNormalizeMeta = {
  categoriesInferred?: boolean;
  fallbackUuids?: string[];
  defaultUuid?: string;
};

type CategorizeFormWithInferred = ICategorizeForm & {
  categories?: string[];
  default_category?: string;
  __normalize_meta?: CategorizeNormalizeMeta;
};

function buildCategorize(edges: Edge[], nodes: Node[], nodeId: string) {
  const node = nodes.find((x) => x.id === nodeId);
  const params = { ...(node?.data.form ?? {}) } as CategorizeFormWithInferred;
  if (node && node.data.label === Operator.Categorize) {
    const subEdges = edges.filter((x) => x.source === nodeId);

    const items = params.items || [];
    const meta = params.__normalize_meta;
    if (meta) {
      if (meta.categoriesInferred === true) {
        const fallback = new Set(
          Array.isArray(meta.fallbackUuids) ? meta.fallbackUuids : [],
        );
        params.categories = items
          .filter((item) => !fallback.has(item.uuid))
          .map((item) => item.name);
      }
      if (typeof meta.defaultUuid === 'string' && meta.defaultUuid) {
        const defaultItem = items.find(
          (item) => item.uuid === meta.defaultUuid,
        );
        if (defaultItem) {
          params.default_category = defaultItem.name;
        } else {
          delete params.default_category;
        }
      }
      // Retain the marker in component params so a components-only reload can
      // keep synchronizing generated categories/defaults on later edits.
    }

    const nextCategoryDescription = items.reduce<
      ICategorizeForm['category_description']
    >((pre, val) => {
      const key = val.name;
      pre[key] = {
        ...omit(val, 'name', 'uuid'),
        examples: val.examples?.map((x) => x.value) || [],
        to: filterTargetsBySourceHandleId(subEdges, val.uuid),
      };
      return pre;
    }, {});

    params.category_description = nextCategoryDescription;
  }
  return omit(params, 'items');
}

function buildScoredSwitch(edges: Edge[], nodes: Node[], nodeId: string) {
  const node = nodes.find((x) => x.id === nodeId);
  const params = { ...(node?.data.form ?? {}) } as Record<string, any>;
  if (node && node.data.label === Operator.ScoredSwitch) {
    const subEdges = edges.filter((x) => x.source === nodeId);
    const items = (params.items || []) as Array<{
      name: string;
      description?: string;
      uuid: string;
    }>;
    const escalateEnabled = showsScoredSwitchEscalateHandle(
      params.escalate_enabled,
      params.field_mode,
    );
    params.escalate_enabled = escalateEnabled;
    params.options = items.map((item) => ({
      name: item.name,
      description: item.description,
      uuid: item.uuid,
      to: filterTargetsBySourceHandleId(subEdges, item.uuid),
    }));
    params.escalate_to = escalateEnabled
      ? filterTargetsBySourceHandleId(subEdges, ScoredSwitchEscalateHandleId)
      : [];
    params.field_to =
      params.field_mode === true
        ? filterTargetsBySourceHandleId(subEdges, NodeHandleId.End)
        : [];
    if (Array.isArray(params.tasks)) {
      params.tasks = params.tasks.map((task: Record<string, unknown>) =>
        omit(task, '_key'),
      );
    }
  }
  return omit(params, 'items');
}

const removeUselessDataInTheOperator = curry(
  (operatorName: string, params: Record<string, unknown>) => {
    if (operatorName === Operator.Categorize) {
      return removeUselessFieldsFromValues(params, '');
    }
    return params;
  },
);

const buildOperatorParams = (operatorName: string) =>
  removeUselessDataInTheOperator(operatorName);

const ExcludeOperators = [Operator.Note, Operator.Tool, Operator.Placeholder];

// construct a dsl based on the node information of the graph
export const buildDslComponentsByGraph = (
  nodes: RAGFlowNodeType[],
  edges: Edge[],
  oldDslComponents: DSLComponents,
): DSLComponents => {
  const components: DSLComponents = {};

  nodes
    ?.filter(
      (x) =>
        !ExcludeOperators.some((y) => y === x.data.label) &&
        !isBottomSubAgent(edges, x.id),
    )
    .forEach((x) => {
      const id = x.id;
      const operatorName = x.data.label;
      let params = x?.data.form ?? {};

      switch (operatorName) {
        case Operator.Agent: {
          const { params: formData } = buildAgentTools(edges, nodes, id);
          params = {
            ...formData,
            exception_goto: buildAgentExceptionGoto(edges, id),
          };
          break;
        }
        case Operator.Categorize:
          params = buildCategorize(edges, nodes, id);
          break;
        case Operator.ScoredSwitch:
          params = buildScoredSwitch(edges, nodes, id);
          break;

        case Operator.Switch: {
          const switchParams = params as ISwitchForm;
          const branchEdges = edges.filter((edge) => edge.source === id);
          params = {
            ...switchParams,
            conditions: (switchParams.conditions ?? []).map(
              (condition, index) => ({
                ...condition,
                to: filterTargetsBySourceHandleId(
                  branchEdges,
                  generateSwitchHandleText(index),
                ),
              }),
            ),
            [SwitchElseTo]: filterTargetsBySourceHandleId(
              branchEdges,
              SwitchElseTo,
            ),
          };
          break;
        }

        case Operator.Parser:
          params = transformParserParams(params);
          break;

        case Operator.TokenChunker:
          params = transformTokenChunkerParams(params);
          break;

        case Operator.GeneralChunker:
          params = transformGeneralChunkerParams(params);
          break;

        case Operator.TitleChunker:
          params = transformTitleChunkerParams(params);
          break;
        case Operator.ManualChunker:
          // These fields are UI-only for the manual chunker and are not read
          // by the backend ManualChunker component (manual.go pins method=group,
          // ignores the token cap).
          params = transformTitleChunkerParams(
            omit(params, [
              'include_heading_content',
              'chunk_token_cap',
              'hierarchyChunkTokenCap',
              'groupChunkTokenCap',
            ]) as any,
          );
          break;
        case Operator.Extractor:
          params = transformExtractorParams(params);
          break;
        case Operator.DataOperations:
          params = transformDataOperationsParams(params);
          break;
        case Operator.Begin:
          params = transformBeginParams(params);
          break;
        case Operator.UserFillUp:
          if (Array.isArray(params.inputs)) {
            params = {
              ...params,
              inputs: (params.inputs as BeginQuery[]).reduce(
                (
                  inputs: Record<string, Omit<BeginQuery, 'key'>>,
                  { key, ...value }: BeginQuery,
                ) => {
                  inputs[key] = value;
                  return inputs;
                },
                {},
              ),
            };
          }
          break;
        default:
          break;
      }

      components[id] = {
        obj: {
          ...(oldDslComponents[id]?.obj ?? {}),
          component_name: operatorName,
          params: buildOperatorParams(operatorName)(params) ?? {},
        },
        downstream: buildComponentDownstreamOrUpstream(edges, id, true, nodes),
        upstream: buildComponentDownstreamOrUpstream(edges, id, false, nodes),
        parent_id: x?.parentId,
      };
    });

  return components;
};

export const buildDslGlobalVariables = (
  dsl: DSL,
  globalVariables?: Record<string, GlobalVariableType>,
) => {
  if (!globalVariables) {
    return { globals: dsl.globals, variables: dsl.variables || {} };
  }

  const globalVariablesTemp: Record<string, any> = {};
  const globalSystem: Record<string, any> = {};
  Object.keys(dsl.globals)?.forEach((key) => {
    if (key.indexOf('sys') > -1) {
      globalSystem[key] = dsl.globals[key];
    }
  });
  Object.keys(globalVariables).forEach((key) => {
    globalVariablesTemp['env.' + key] = globalVariables[key].value;
  });

  const globalVariablesResult = {
    ...globalSystem,
    ...globalVariablesTemp,
  };
  return { globals: globalVariablesResult, variables: globalVariables };
};
