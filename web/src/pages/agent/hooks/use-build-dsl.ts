import { useQueryClient } from '@tanstack/react-query';
import { AgentKeys, useFetchAgent } from '@/hooks/use-agent-request';
import {
  GlobalVariableType,
  IFlow,
  RAGFlowNodeType,
} from '@/interfaces/database/agent';
import { useCallback } from 'react';
import { useParams } from 'react-router';
import useGraphStore from '../store';
import { graphToDsl } from '../utils/dsl-bridge';

export const useBuildDslData = () => {
  const { id } = useParams();
  const { data } = useFetchAgent();
  const queryClient = useQueryClient();

  const buildDslData = useCallback(
    (
      currentNodes?: RAGFlowNodeType[],
      otherParam?: { globalVariables: Record<string, GlobalVariableType> },
    ) => {
      // Read the store and the detail cache at send time. A background save
      // must not replay a DSL captured when the color was clicked.
      const live = useGraphStore.getState();
      const cached = queryClient.getQueryData<IFlow>(AgentKeys.detail(id));
      return graphToDsl(
        currentNodes ?? live.nodes,
        live.edges,
        cached?.dsl ?? data?.dsl ?? {},
        otherParam?.globalVariables,
        live.canvasBackground,
      );
    },
    [data?.dsl, id, queryClient],
  );

  return { buildDslData };
};
