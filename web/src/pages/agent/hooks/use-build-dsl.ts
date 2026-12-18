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

import { useQueryClient } from '@tanstack/react-query';
import { Edge } from '@xyflow/react';
import { AgentKeys, useFetchAgent } from '@/hooks/use-agent-request';
import {
  CanvasBackgroundSetting,
  DSL,
  GlobalVariableType,
  IFlow,
  RAGFlowNodeType,
} from '@/interfaces/database/agent';
import { useCallback } from 'react';
import { useParams } from 'react-router';
import useGraphStore from '../store';
import { graphToDsl } from '../utils/dsl-bridge';

// Graph captured before a route change. The live store may already belong to
// the next canvas by the time a waited save is allowed to run.
// `dsl`, when set, is a detail read taken after that canvas left the screen.
export type CanvasDslSurface = {
  edges?: Edge[];
  canvasBackground?: CanvasBackgroundSetting;
  dsl?: DSL;
  // Background flushes must not send the title closed over when the color was
  // chosen. A rename that lands while they wait would otherwise be reverted.
  omitTitle?: boolean;
  // Departure snapshots are stale once any later draft write commits.
  expectedDraftEpoch?: number;
  // Patch only the background onto the DSL read inside the draft queue.
  // The live graph is not sent, so a newer draft is not replaced by this write.
  backgroundOnly?: boolean;
  // Run already checked these nodes and edges. Do not read the live store.
  lockCheckedGraph?: boolean;
};

// A leave flush passes the DSL it just loaded. That copy wins over the detail
// cache and over the DSL closed over at render, both of which can still hold
// a variable the server has already deleted.
export function canvasSaveBaseDsl(
  surfaceDsl: DSL | undefined,
  cachedDsl: DSL | undefined,
  renderedDsl: DSL | undefined,
): DSL {
  return surfaceDsl ?? cachedDsl ?? renderedDsl ?? ({} as DSL);
}

export const useBuildDslData = () => {
  const { id } = useParams();
  const { data } = useFetchAgent();
  const queryClient = useQueryClient();

  const buildDslData = useCallback(
    (
      currentNodes?: RAGFlowNodeType[],
      otherParam?: { globalVariables: Record<string, GlobalVariableType> },
      surface?: CanvasDslSurface,
    ) => {
      // Read the store and the detail cache at send time. A background save
      // must not replay a DSL captured when the color was clicked. A flush
      // that had to wait passes `surface` so it cannot read the next canvas.
      const live = useGraphStore.getState();
      const cached = queryClient.getQueryData<IFlow>(AgentKeys.detail(id));
      const nodes = surface?.lockCheckedGraph
        ? (currentNodes ?? [])
        : (currentNodes ?? live.nodes);
      const edges = surface?.lockCheckedGraph
        ? (surface.edges ?? [])
        : (surface?.edges ?? live.edges);
      return graphToDsl(
        nodes,
        edges,
        canvasSaveBaseDsl(surface?.dsl, cached?.dsl, data?.dsl),
        otherParam?.globalVariables,
        surface?.canvasBackground ?? live.canvasBackground,
      );
    },
    [data?.dsl, id, queryClient],
  );

  return { buildDslData };
};
