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

import { AgentGlobals, AgentStructuredOutputField } from '@/constants/agent';
import { useFetchAgent } from '@/hooks/use-agent-request';
import { RAGFlowNodeType } from '@/interfaces/database/agent';
import {
  buildNodeOutputOptions,
  buildOutputOptions,
  buildUpstreamNodeOutputOptions,
  isAgentStructured,
} from '@/utils/canvas-util';
import { t } from 'i18next';
import { flatten, isEmpty, toLower } from 'lodash';
import get from 'lodash/get';
import { MessageSquareCode } from 'lucide-react';
import { useCallback, useContext, useEffect, useMemo, useState } from 'react';
import {
  AgentDialogueMode,
  AgentVariableType,
  BeginId,
  BeginQueryType,
  BeginQueryTypeMap,
  JsonSchemaDataType,
  Operator,
  VariableType,
} from '../constant';
import { AgentFormContext, useCanvasSnapshot } from '../context';
import { buildBeginInputListFromObject } from '../form/begin-form/utils';
import { BeginQuery } from '../interface';
import OperatorIcon from '@/components/operator-icon';
import useGraphStore from '../store';
import {
  useFindAgentStructuredOutputLabelByValue,
  useFindAgentStructuredOutputTypeByValue,
} from './use-build-structured-output';
import {
  useSnapshotAwareEdges,
  useSnapshotAwareGetNode,
  useSnapshotAwareGetOperatorTypeFromId,
  useSnapshotAwareNodes,
} from './use-snapshot-graph';

export function useSelectBeginNodeDataInputs() {
  const getNode = useSnapshotAwareGetNode();

  return buildBeginInputListFromObject(
    getNode(BeginId)?.data?.form?.inputs ?? {},
  );
}

export function useIsTaskMode(isTask?: boolean) {
  const getNode = useGraphStore((state) => state.getNode);

  return useMemo(() => {
    if (typeof isTask === 'boolean') {
      return isTask;
    }
    const node = getNode(BeginId);
    return node?.data?.form?.mode === AgentDialogueMode.Task;
  }, [getNode, isTask]);
}

export const useGetBeginNodeDataQuery = () => {
  const getNode = useGraphStore((state) => state.getNode);

  const getBeginNodeDataQuery = useCallback(() => {
    return buildBeginInputListFromObject(
      get(getNode(BeginId), 'data.form.inputs', {}),
    );
  }, [getNode]);

  return getBeginNodeDataQuery;
};

export const useGetBeginNodeDataInputs = () => {
  const getNode = useGraphStore((state) => state.getNode);

  const inputs = get(getNode(BeginId), 'data.form.inputs', {});

  const beginNodeDataInputs = useMemo(() => {
    return buildBeginInputListFromObject(inputs);
  }, [inputs]);

  return beginNodeDataInputs;
};

export const useGetBeginNodeDataQueryIsSafe = () => {
  const [isBeginNodeDataQuerySafe, setIsBeginNodeDataQuerySafe] =
    useState(false);
  const inputs = useSelectBeginNodeDataInputs();
  const nodes = useGraphStore((state) => state.nodes);

  useEffect(() => {
    const query: BeginQuery[] = inputs;
    const isSafe = !query.some((q) => !q.optional && q.type === 'file');
    setIsBeginNodeDataQuerySafe(isSafe);
  }, [inputs, nodes]);

  return isBeginNodeDataQuerySafe;
};

export function useBuildUpstreamNodeOutputOptions(nodeId?: string) {
  const nodes = useSnapshotAwareNodes();
  const edges = useSnapshotAwareEdges();

  return useMemo(() => {
    return buildUpstreamNodeOutputOptions({
      nodes,
      edges,
      nodeId,
    });
  }, [edges, nodeId, nodes]);
}

export function useBuildParentOutputOptions(parentId?: string) {
  const getNode = useSnapshotAwareGetNode();
  const getOperatorTypeFromId = useSnapshotAwareGetOperatorTypeFromId();
  const parentNode = getNode(parentId);

  const parentType = getOperatorTypeFromId(parentId);

  if (
    parentType &&
    [Operator.Loop].includes(parentType as Operator) &&
    parentNode
  ) {
    const options = buildOutputOptions(parentNode);
    if (options) {
      return [options];
    }
  }

  return [];
}

// exclude nodes with branches
const ExcludedNodes = [
  Operator.Categorize,
  Operator.ScoredSwitch,
  Operator.Begin,
  Operator.Note,
];

const StringList = [
  BeginQueryType.Line,
  BeginQueryType.Paragraph,
  BeginQueryType.Options,
];

function transferToVariableType(type: string) {
  if (StringList.some((x) => x === type)) {
    return VariableType.String;
  }
  return type;
}

export function useBuildBeginDynamicVariableOptions() {
  const inputs = useSelectBeginNodeDataInputs();

  const options = useMemo(() => {
    return [
      {
        label: <span>{t('flow.beginInput')}</span>,
        title: t('flow.beginInput'),
        options: inputs.map((x) => ({
          label: x.name,
          parentLabel: <span>{t('flow.beginInput')}</span>,
          icon: (
            <OperatorIcon
              name={Operator.Begin}
              className="
                p-0 mr-1 relative
                before:-z-10 before:content-[''] before:absolute before:inset-0
                before:-m-[.25em] before:bg-accent-primary before:rounded-sm"
            />
          ),
          value: `begin@${x.key}`,
          type: transferToVariableType(x.type),
        })),
      },
    ];
  }, [inputs]);

  return options;
}

const Env = 'env.';

function splitOperatorOutputValue(value?: string) {
  if (!value) {
    return {};
  }

  const [nodeId, output] = value.split('@');
  return { nodeId, output };
}

function filterDocGeneratorDownloadOutputOptions<
  Group extends {
    options: Array<{ value?: string } & Record<string, any>>;
  },
>(
  groups: Group[],
  allowDocGeneratorDownloadOutput: boolean,
  getOperatorTypeFromId: (nodeId?: string) => string | undefined,
): Group[] {
  return groups.map((group) => ({
    ...group,
    options: group.options.filter((option) => {
      const { nodeId, output } = splitOperatorOutputValue(option.value);
      if (
        output === 'download' &&
        getOperatorTypeFromId(nodeId) === Operator.DocGenerator
      ) {
        return allowDocGeneratorDownloadOutput;
      }

      return true;
    }),
  }));
}

export function useBuildGlobalWithBeginVariableOptions() {
  const snapshot = useCanvasSnapshot();
  const { data } = useFetchAgent();
  const dynamicBeginOptions = useBuildBeginDynamicVariableOptions();
  const globals = snapshot?.globals ?? data?.dsl?.globals ?? {};
  const globalOptions = Object.entries(globals)
    .filter(([key]) => !key.startsWith(Env))
    .map(([key, value]) => ({
      label: key,
      value: key,
      icon: (
        <OperatorIcon
          name={Operator.Begin}
          className="
            p-0 mr-1 relative
            before:-z-10 before:content-[''] before:absolute before:inset-0
            before:-m-[.25em] before:bg-accent-primary before:rounded-sm"
        />
      ),
      parentLabel: <span>{t('flow.beginInput')}</span>,
      type: Array.isArray(value)
        ? `${VariableType.Array}${key === AgentGlobals.SysFiles ? '<file>' : ''}`
        : typeof value,
    }));

  return [
    {
      ...dynamicBeginOptions[0],
      options: [...(dynamicBeginOptions[0]?.options ?? []), ...globalOptions],
    },
  ];
}

export function useBuildConversationVariableOptions() {
  const snapshot = useCanvasSnapshot();
  const { data } = useFetchAgent();

  const conversationVariables = useMemo(
    () => snapshot?.variables ?? data?.dsl?.variables ?? {},
    [snapshot, data?.dsl?.variables],
  );

  const options = useMemo(() => {
    return [
      {
        label: <span>{t('flow.conversationVariable')}</span>,
        title: t('flow.conversationVariable'),
        options: Object.entries(conversationVariables).map(([key, value]) => {
          const keyWithPrefix = `${Env}${key}`;
          return {
            label: keyWithPrefix,
            parentLabel: <span>{t('flow.conversationVariable')}</span>,
            icon: <MessageSquareCode className="size-3" />,
            value: keyWithPrefix,
            type: value.type,
          };
        }),
      },
    ];
  }, [conversationVariables]);

  return options;
}

export const useBuildVariableOptions = (nodeId?: string, parentId?: string) => {
  const upstreamNodeOutputOptions = useBuildUpstreamNodeOutputOptions(nodeId);
  const parentNodeOutputOptions = useBuildParentOutputOptions(parentId);
  const parentUpstreamNodeOutputOptions =
    useBuildUpstreamNodeOutputOptions(parentId);

  const options = useMemo(() => {
    return [
      ...upstreamNodeOutputOptions,
      ...parentNodeOutputOptions,
      ...parentUpstreamNodeOutputOptions,
    ];
  }, [
    upstreamNodeOutputOptions,
    parentNodeOutputOptions,
    parentUpstreamNodeOutputOptions,
  ]);

  return options;
};

export type BuildQueryVariableOptions = {
  nodeIds?: string[];
  variablesExceptOperatorOutputs?: AgentVariableType[];
};

export function useBuildQueryVariableOptions({
  n,
  nodeIds = [],
  variablesExceptOperatorOutputs, // Variables other than operator output variables
}: {
  n?: RAGFlowNodeType;
} & BuildQueryVariableOptions = {}) {
  const node = useContext(AgentFormContext) || n;
  const nodes = useSnapshotAwareNodes();
  const getOperatorTypeFromId = useSnapshotAwareGetOperatorTypeFromId();

  const options = useBuildVariableOptions(node?.id, node?.parentId);

  const conversationOptions = useBuildConversationVariableOptions();

  const globalWithBeginVariableOptions =
    useBuildGlobalWithBeginVariableOptions();

  const AgentVariableOptionsMap = {
    [AgentVariableType.Begin]: globalWithBeginVariableOptions,
    [AgentVariableType.Conversation]: conversationOptions,
  };
  const allowDocGeneratorDownloadOutput =
    node?.data?.label === Operator.Message;

  const nextOptions = useMemo(() => {
    return filterDocGeneratorDownloadOutputOptions(
      [...globalWithBeginVariableOptions, ...conversationOptions, ...options],
      allowDocGeneratorDownloadOutput,
      getOperatorTypeFromId,
    );
  }, [
    allowDocGeneratorDownloadOutput,
    conversationOptions,
    getOperatorTypeFromId,
    globalWithBeginVariableOptions,
    options,
  ]);

  // Which options are entirely under external control?
  if (!isEmpty(nodeIds) || !isEmpty(variablesExceptOperatorOutputs)) {
    const nodeOutputOptions = buildNodeOutputOptions({ nodes, nodeIds });

    const variablesExceptOperatorOutputsOptions =
      variablesExceptOperatorOutputs?.map((x) => AgentVariableOptionsMap[x]) ??
      [];

    return filterDocGeneratorDownloadOutputOptions(
      [...flatten(variablesExceptOperatorOutputsOptions), ...nodeOutputOptions],
      allowDocGeneratorDownloadOutput,
      getOperatorTypeFromId,
    );
  }
  return nextOptions;
}

export function useFilterQueryVariableOptionsByTypes({
  types,
  nodeIds = [],
  variablesExceptOperatorOutputs,
}: {
  types?: (JsonSchemaDataType | VariableType)[];
} & BuildQueryVariableOptions) {
  const nextOptions = useBuildQueryVariableOptions({
    nodeIds,
    variablesExceptOperatorOutputs,
  });

  const filteredOptions = useMemo(() => {
    return !isEmpty(types)
      ? nextOptions.map((x) => {
          return {
            ...x,
            options: x.options.filter(
              (y) =>
                types?.some((x) => {
                  const lowerX = toLower(x);
                  const lowerYType = toLower(y.type);
                  return lowerX.startsWith('array')
                    ? lowerYType.includes(lowerX)
                    : lowerYType === lowerX ||
                        (lowerX === toLower(VariableType.File) &&
                          lowerYType === `array<${lowerX}>`);
                }) ||
                // agent structured output
                isAgentStructured(
                  y.value,
                  y.value?.slice(-AgentStructuredOutputField.length),
                ),
            ),
          };
        })
      : nextOptions;
  }, [nextOptions, types]);

  return filteredOptions;
}

export function useBuildComponentIdOptions(nodeId?: string, parentId?: string) {
  const nodes = useSnapshotAwareNodes();

  // Limit the nodes inside iteration to only reference peer nodes with the same parentId and other external nodes other than their parent nodes
  const filterChildNodesToSameParentOrExternal = useCallback(
    (node: RAGFlowNodeType) => {
      // Node inside iteration
      if (parentId) {
        return (
          (node.parentId === parentId || node.parentId === undefined) &&
          node.id !== parentId
        );
      }

      return node.parentId === undefined; // The outermost node
    },
    [parentId],
  );

  const componentIdOptions = useMemo(() => {
    return nodes
      .filter(
        (x) =>
          x.id !== nodeId &&
          !ExcludedNodes.some((y) => y === x.data.label) &&
          filterChildNodesToSameParentOrExternal(x),
      )
      .map((x) => ({ label: x.data.name, value: x.id }));
  }, [nodes, nodeId, filterChildNodesToSameParentOrExternal]);

  return [
    {
      label: <span>Component Output</span>,
      title: 'Component Output',
      options: componentIdOptions,
    },
  ];
}

export function useBuildComponentIdAndBeginOptions(
  nodeId?: string,
  parentId?: string,
) {
  const componentIdOptions = useBuildComponentIdOptions(nodeId, parentId);
  const beginOptions = useBuildBeginDynamicVariableOptions();

  return [...beginOptions, ...componentIdOptions];
}

export const useGetComponentLabelByValue = (nodeId: string) => {
  const options = useBuildComponentIdAndBeginOptions(nodeId);

  const flattenOptions = useMemo(() => {
    return flatOptions(options);
  }, [options]);

  const getLabel = useCallback(
    (val?: string) => {
      return flattenOptions.find((x) => x.value === val)?.label;
    },
    [flattenOptions],
  );
  return getLabel;
};

export function flatOptions<
  Option extends { value?: string } & Record<string, any>,
>(groups: Array<{ options: Option[] }>) {
  return groups.reduce<Option[]>((pre, cur) => {
    return [...pre, ...cur.options];
  }, []);
}

export function useFlattenQueryVariableOptions({
  nodeId,
  nodeIds = [],
  variablesExceptOperatorOutputs,
}: {
  nodeId?: string;
} & BuildQueryVariableOptions = {}) {
  const getNode = useSnapshotAwareGetNode();
  const nextOptions = useBuildQueryVariableOptions({
    n: getNode(nodeId),
    nodeIds,
    variablesExceptOperatorOutputs,
  });

  const flattenOptions = useMemo(() => {
    return flatOptions(nextOptions);
  }, [nextOptions]);

  return flattenOptions;
}

export function useGetVariableLabelOrTypeByValue({
  nodeId,
  nodeIds = [],
  variablesExceptOperatorOutputs,
}: {
  nodeId?: string;
} & BuildQueryVariableOptions = {}) {
  const flattenOptions = useFlattenQueryVariableOptions({
    nodeId,
    nodeIds,
    variablesExceptOperatorOutputs,
  });
  const findAgentStructuredOutputTypeByValue =
    useFindAgentStructuredOutputTypeByValue();
  const findAgentStructuredOutputLabel =
    useFindAgentStructuredOutputLabelByValue();

  const getItem = useCallback(
    (val?: string) => {
      return flattenOptions.find((x) => x.value === val);
    },
    [flattenOptions],
  );

  const getLabel = useCallback(
    (val?: string) => {
      const item = getItem(val);
      if (item) {
        return (
          <div>
            {item.parentLabel} / {item.label}
          </div>
        );
      }
      return getItem(val)?.label || findAgentStructuredOutputLabel(val);
    },
    [findAgentStructuredOutputLabel, getItem],
  );

  const getType = useCallback(
    (val?: string) => {
      const currentType =
        getItem(val)?.type || findAgentStructuredOutputTypeByValue(val);

      if (currentType && currentType in BeginQueryTypeMap) {
        return BeginQueryTypeMap[currentType as BeginQueryType];
      }

      return currentType;
    },
    [findAgentStructuredOutputTypeByValue, getItem],
  );

  return { getLabel, getType };
}
