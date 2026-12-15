import { useQueryClient } from '@tanstack/react-query';
import { Edge } from '@xyflow/react';
import { AgentKeys, useFetchAgent } from '@/hooks/use-agent-request';
import {
  CanvasBackgroundSetting,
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
export type CanvasDslSurface = {
  edges: Edge[];
  canvasBackground: CanvasBackgroundSetting;
};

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
      return graphToDsl(
        currentNodes ?? live.nodes,
        surface?.edges ?? live.edges,
        cached?.dsl ?? data?.dsl ?? {},
        otherParam?.globalVariables,
        surface?.canvasBackground ?? live.canvasBackground,
      );
    },
    [data?.dsl, id, queryClient],
  );

  return { buildDslData };
};
