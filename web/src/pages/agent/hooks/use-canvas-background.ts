import { canvasBackgroundKey } from '@/components/canvas/canvas-background';
import { AgentApiAction, AgentKeys } from '@/hooks/use-agent-request';
import { CanvasBackgroundSetting, IFlow } from '@/interfaces/database/agent';
import { QueryClient, useQueryClient } from '@tanstack/react-query';
import { useCallback, useLayoutEffect, useRef } from 'react';
import { useParams } from 'react-router';
import useGraphStore from '../store';
import { useSaveGraph } from './use-save-graph';

const delay = (ms: number) =>
  new Promise<void>((resolve) => {
    window.setTimeout(resolve, ms);
  });

async function waitForSettledSaves(queryClient: QueryClient, agentId?: string) {
  const busy = () =>
    queryClient.isMutating({ mutationKey: [AgentApiAction.SaveAgent] }) > 0 ||
    queryClient.isFetching({ queryKey: AgentKeys.detail(agentId) }) > 0;

  // A conversation-variable save invalidates agent detail after the mutation
  // settles. Wait until that refresh is idle so the follow-up save reads the
  // variables that just landed, instead of putting the previous DSL over them.
  await delay(40);
  while (busy()) await delay(40);
  await delay(40);
  while (busy()) await delay(40);
}

export function usePersistCanvasBackground() {
  const { id } = useParams();
  const queryClient = useQueryClient();
  const { saveGraph } = useSaveGraph(false, true);
  const saveRef = useRef(saveGraph);
  const idRef = useRef(id);
  const queryClientRef = useRef(queryClient);
  const runningRef = useRef(false);
  const rerunRef = useRef(false);
  const pendingRef = useRef(false);
  const timerRef = useRef<number | undefined>(undefined);

  const persist = useCallback(async function persistBackground() {
    if (runningRef.current) {
      rerunRef.current = true;
      return;
    }
    runningRef.current = true;
    try {
      do {
        rerunRef.current = false;
        const epoch = useGraphStore.getState().canvasLoadEpoch;
        await waitForSettledSaves(queryClientRef.current, idRef.current);
        const live = useGraphStore.getState();
        if (live.canvasLoadEpoch !== epoch) return;
        const cached = queryClientRef.current.getQueryData<IFlow>(
          AgentKeys.detail(idRef.current),
        );
        const serverNodes = cached?.dsl?.graph?.nodes?.length ?? 0;
        if (
          live.nodes.length === 0 &&
          live.edges.length === 0 &&
          serverNodes > 0
        ) {
          return;
        }
        const seen = canvasBackgroundKey(live.canvasBackground);
        await saveRef.current(undefined, undefined, undefined, true);
        const after = useGraphStore.getState();
        if (after.canvasLoadEpoch !== epoch) return;
        if (canvasBackgroundKey(after.canvasBackground) !== seen) {
          rerunRef.current = true;
        }
      } while (rerunRef.current);
    } finally {
      runningRef.current = false;
      if (rerunRef.current) {
        rerunRef.current = false;
        void persistBackground();
      }
    }
  }, []);

  useLayoutEffect(() => {
    saveRef.current = saveGraph;
    idRef.current = id;
    queryClientRef.current = queryClient;
  }, [id, queryClient, saveGraph]);

  useLayoutEffect(() => {
    return () => {
      window.clearTimeout(timerRef.current);
      if (!pendingRef.current) return;
      pendingRef.current = false;
      // Build the DSL before the next canvas empties the shared store.
      void saveRef.current(undefined, undefined, undefined, true);
    };
  }, []);

  return useCallback(
    (next: CanvasBackgroundSetting) => {
      useGraphStore.getState().setCanvasBackground(next);
      pendingRef.current = true;
      window.clearTimeout(timerRef.current);
      timerRef.current = window.setTimeout(() => {
        pendingRef.current = false;
        void persist();
      }, 250);
    },
    [persist],
  );
}
