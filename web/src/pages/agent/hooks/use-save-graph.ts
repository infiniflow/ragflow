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

import message from '@/components/ui/message';
import { ModelTypeMap } from '@/components/model-tree-select';
import { useModelValidIds } from '@/hooks/use-llm-request';
import { Operator } from '../constant';
import { useFetchAgent, useSaveAgent } from '@/hooks/use-agent-request';
import { useFetchCanvasPresence } from '@/ee/hooks/use-agent-presence';
import { useCanEditAgent } from '@/ee/pages/agent/can-edit-agent';
import {
  GlobalVariableType,
  RAGFlowNodeType,
} from '@/interfaces/database/agent';
import { formatDate } from '@/utils/date';
import i18n from '@/locales/config';
import { useDebounceEffect } from 'ahooks';
import { useCallback, useEffect, useState } from 'react';
import { useParams } from 'react-router';
import useGraphStore from '../store';
import { collectCanvasIssues } from '../utils/canvas-checklist';
import { useBuildDslData } from './use-build-dsl';

export const useSaveGraph = (
  showMessage: boolean = true,
  skipDetailRefresh: boolean = false,
) => {
  const { data } = useFetchAgent();
  const { data: presence } = useFetchCanvasPresence();
  const canEdit = useCanEditAgent(
    presence.operator_permission ?? 0,
    data?.tenant_id,
  );
  const { saveAgent, loading } = useSaveAgent(showMessage, skipDetailRefresh);
  const { id } = useParams();
  const { buildDslData } = useBuildDslData();

  // Draft saving is independent of run-readiness checks.
  const saveGraph = useCallback(
    async (
      currentNodes?: RAGFlowNodeType[],
      otherParam?: {
        globalVariables: Record<string, GlobalVariableType>;
      },
      release?: boolean,
      autosave?: boolean,
      alias?: string,
    ) => {
      if (!id || !canEdit) {
        return;
      }

      try {
        const params: Record<string, any> = {
          id,
          title: data.title,
          dsl: buildDslData(currentNodes, otherParam),
        };

        if (release) {
          params.release = 'true';
        }
        // Both the debounced auto-save and the explicit Save button pass
        // autosave:true so the backend refreshes only the live draft and never
        // mints a new version. Only publishing (release) writes a version row,
        // optionally carrying an alias into user_canvas_version.
        if (autosave) {
          params.autosave = true;
        }
        if (alias) {
          params.alias = alias;
        }

        return await saveAgent(params);
      } catch (error) {
        message.error(
          error instanceof Error && error.message
            ? error.message
            : i18n.t('message.requestError'),
        );
        return undefined;
      }
    },
    [id, data.title, buildDslData, saveAgent, canEdit],
  );

  return { saveGraph, loading, canEdit };
};

export const useSaveGraphBeforeOpeningDebugDrawer = (show: () => void) => {
  const { saveGraph, loading, canEdit } = useSaveGraph();
  const { data: agent, loading: agentLoading } = useFetchAgent();
  const { resolveValidIds } = useModelValidIds(
    ModelTypeMap.llm_id,
    agent?.tenant_id,
    agentLoading ? null : (agent?.user_id ?? null),
  );

  const handleRun = useCallback(
    async (nextNodes?: RAGFlowNodeType[]) => {
      const { nodes, edges, editedNodeFormIds } = useGraphStore.getState();
      const inputs = { nodes: nextNodes ?? nodes, edges, editedNodeFormIds };
      let issue = collectCanvasIssues({
        nodes: nextNodes ?? nodes,
        edges,
        editedNodeFormIds,
      }).find((issue) => issue.blocksRun);
      if (
        !issue &&
        inputs.nodes.some((node) => node.data?.label === Operator.Agent)
      ) {
        try {
          const modelValidIds = await resolveValidIds();
          issue = collectCanvasIssues({ ...inputs, modelValidIds }).find(
            (issue) => issue.blocksRun,
          );
        } catch {
          message.error(i18n.t('common.modelUnavailable'));
          return;
        }
      }
      if (issue) {
        message.error(
          `${issue.nodeName}: ${i18n.t(issue.messageKey, issue.messageParams)}`,
        );
        return;
      }
      if (canEdit) {
        const saveRet = await saveGraph(nextNodes, undefined, undefined, true);
        if (saveRet?.code !== 0) return;
      }

      // Read-only operators run the persisted canvas without updating it.
      show();
    },
    [saveGraph, show, resolveValidIds, canEdit],
  );

  return { handleRun, loading };
};

export function shouldAutosaveCanvas({
  chatDrawerVisible,
  agentId,
  agentLoaded,
  nodeCount,
  edgeCount,
}: {
  chatDrawerVisible: boolean;
  agentId?: string;
  agentLoaded: boolean;
  nodeCount: number;
  edgeCount: number;
}): boolean {
  if (chatDrawerVisible) {
    return false;
  }
  if (!agentId || !agentLoaded) {
    return false;
  }
  // An empty store is the Zustand default and also the fallback when DSL has
  // not been applied yet. Autosaving it would PUT components:{} over a real
  // pipeline (#18771). Explicit Save still persists an empty canvas.
  if (nodeCount === 0 && edgeCount === 0) {
    return false;
  }
  return true;
}

export const useWatchAgentChange = (chatDrawerVisible: boolean) => {
  const [time, setTime] = useState<string>();
  const { id } = useParams();
  const nodes = useGraphStore((state) => state.nodes);
  const edges = useGraphStore((state) => state.edges);
  const { saveGraph, canEdit } = useSaveGraph(false, true);
  const { data: flowDetail } = useFetchAgent();

  const setSaveTime = useCallback((updateTime: number) => {
    setTime(formatDate(updateTime));
  }, []);

  useEffect(() => {
    setSaveTime(flowDetail?.update_time);
  }, [flowDetail, setSaveTime]);

  const saveAgent = useCallback(async () => {
    if (
      !shouldAutosaveCanvas({
        chatDrawerVisible,
        agentId: id,
        agentLoaded: Boolean(flowDetail?.id),
        nodeCount: nodes.length,
        edgeCount: edges.length,
      }) ||
      !canEdit
    ) {
      return;
    }
    const ret = await saveGraph(undefined, undefined, undefined, true);
    if (ret?.data?.update_time) {
      setSaveTime(ret.data.update_time);
    }
  }, [
    chatDrawerVisible,
    edges.length,
    flowDetail?.id,
    id,
    nodes.length,
    saveGraph,
    setSaveTime,
    canEdit,
  ]);

  useDebounceEffect(
    () => {
      saveAgent();
    },
    [nodes, edges],
    {
      wait: 1000 * 20,
    },
  );

  return time;
};
