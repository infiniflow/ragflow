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
import {
  AgentApiAction,
  useFetchAgent,
  useSaveAgent,
} from '@/hooks/use-agent-request';
import { useFetchCanvasPresence } from '@/ee/hooks/use-agent-presence';
import { useCanEditAgent } from '@/ee/pages/agent/can-edit-agent';
import {
  GlobalVariableType,
  RAGFlowNodeType,
} from '@/interfaces/database/agent';
import {
  bumpCanvasDraftEpoch,
  canvasDraftEpoch,
  enqueueCanvasDraft,
} from '@/hooks/canvas-draft-queue';
import { formatDate } from '@/utils/date';
import i18n from '@/locales/config';
import { useQueryClient } from '@tanstack/react-query';
import { useDebounceEffect } from 'ahooks';
import { useCallback, useEffect, useState } from 'react';
import { useParams } from 'react-router';
import useGraphStore from '../store';
import { collectCanvasIssues } from '../utils/canvas-checklist';
import { loadDepartingCanvasDsl } from './canvas-background-detail';
import { CanvasDslSurface, useBuildDslData } from './use-build-dsl';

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
      surface?: CanvasDslSurface,
    ) => {
      if (!id || !canEdit) {
        return;
      }

      return enqueueCanvasDraft(id, async () => {
        if (
          surface?.expectedDraftEpoch !== undefined &&
          canvasDraftEpoch(id) !== surface.expectedDraftEpoch
        ) {
          return { code: 0 };
        }
        try {
          if (surface?.backgroundOnly) {
            const fresh = await loadDepartingCanvasDsl(id);
            if (!fresh || !surface.canvasBackground) {
              return { code: 1 };
            }
            // Keep the saved graph, components, and variables. Only the
            // background field changes, so this write cannot put an older
            // graph back over a draft that landed first.
            const saved = await saveAgent({
              id,
              autosave: true,
              dsl: {
                ...fresh,
                canvasBackground: surface.canvasBackground,
              },
            });
            if (saved?.code === 0) bumpCanvasDraftEpoch(id);
            return saved;
          }
          const params: Record<string, any> = {
            id,
            dsl: buildDslData(currentNodes, otherParam, surface),
          };
          // Detached background flushes close over the title from when the
          // color was chosen. Leaving it out keeps a rename that already landed.
          if (!surface?.omitTitle) {
            params.title = data.title;
          }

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

          const saved = await saveAgent(params);
          if (saved?.code === 0) bumpCanvasDraftEpoch(id);
          return saved;
        } catch (error) {
          message.error(
            error instanceof Error && error.message
              ? error.message
              : i18n.t('message.requestError'),
          );
          return undefined;
        }
      });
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
      const {
        nodes,
        edges,
        editedNodeFormIds,
        canvasLoadEpoch: epochAtRun,
      } = useGraphStore.getState();
      const inputs = {
        nodes: (nextNodes ?? nodes).slice(),
        edges: edges.slice(),
        editedNodeFormIds: editedNodeFormIds.slice(),
      };
      const canvasStillOpen = () =>
        useGraphStore.getState().canvasLoadEpoch === epochAtRun;
      let issue = collectCanvasIssues(inputs).find((issue) => issue.blocksRun);
      if (
        !issue &&
        inputs.nodes.some((node) => node.data?.label === Operator.Agent)
      ) {
        try {
          const modelValidIds = await resolveValidIds();
          // Validation awaited. The live store may now belong to another canvas.
          if (!canvasStillOpen()) return;
          issue = collectCanvasIssues({ ...inputs, modelValidIds }).find(
            (issue) => issue.blocksRun,
          );
        } catch {
          if (!canvasStillOpen()) return;
          message.error(i18n.t('common.modelUnavailable'));
          return;
        }
      }
      if (!canvasStillOpen()) return;
      if (issue) {
        message.error(
          `${issue.nodeName}: ${i18n.t(issue.messageKey, issue.messageParams)}`,
        );
        return;
      }
      if (canEdit) {
        const saveRet = await saveGraph(
          inputs.nodes,
          undefined,
          undefined,
          true,
          undefined,
          {
            edges: inputs.edges,
            canvasBackground: useGraphStore.getState().canvasBackground,
            lockCheckedGraph: true,
          },
        );
        if (saveRet?.code !== 0) return;
      }

      // Read-only operators run the persisted canvas without updating it.
      if (!canvasStillOpen()) return;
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
  const queryClient = useQueryClient();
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

  // Background saves skip the detail refresh, so the label has to read the
  // save response time. The response is not written back onto the graph.
  useEffect(() => {
    return queryClient.getMutationCache().subscribe((event) => {
      if (event.type !== 'updated' || event.action?.type !== 'success') {
        return;
      }
      const mutation = event.mutation;
      if (mutation.options.mutationKey?.[0] !== AgentApiAction.SaveAgent) {
        return;
      }
      const variables = mutation.state.variables as { id?: string } | undefined;
      if (variables?.id !== id) return;
      const body = mutation.state.data as
        | { code?: number; data?: { update_time?: number } }
        | undefined;
      const updateTime = body?.data?.update_time;
      if (body?.code === 0 && typeof updateTime === 'number') {
        setSaveTime(updateTime);
      }
    });
  }, [id, queryClient, setSaveTime]);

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
