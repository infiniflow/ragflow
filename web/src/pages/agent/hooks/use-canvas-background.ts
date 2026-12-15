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

function savesAreBusy(queryClient: QueryClient, agentId?: string) {
  return (
    queryClient.isMutating({ mutationKey: [AgentApiAction.SaveAgent] }) > 0 ||
    queryClient.isFetching({ queryKey: AgentKeys.detail(agentId) }) > 0
  );
}

async function waitForSettledSaves(queryClient: QueryClient, agentId?: string) {
  // A conversation-variable save invalidates agent detail after the mutation
  // settles. Wait until that refresh is idle so the follow-up save reads the
  // variables that just landed, instead of putting the previous DSL over them.
  await delay(40);
  while (savesAreBusy(queryClient, agentId)) await delay(40);
  await delay(40);
  while (savesAreBusy(queryClient, agentId)) await delay(40);
}

function emptyStoreWouldClobber(queryClient: QueryClient, agentId?: string) {
  const live = useGraphStore.getState();
  const cached = queryClient.getQueryData<IFlow>(AgentKeys.detail(agentId));
  const serverNodes = cached?.dsl?.graph?.nodes?.length ?? 0;
  return live.nodes.length === 0 && live.edges.length === 0 && serverNodes > 0;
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
  const abandonRef = useRef(false);
  const revisionRef = useRef(0);
  const pendingCanvasRef = useRef<string | undefined>(undefined);
  const pendingEpochRef = useRef(0);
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
        const revision = revisionRef.current;
        const epoch = useGraphStore.getState().canvasLoadEpoch;
        const agentId = idRef.current;
        await waitForSettledSaves(queryClientRef.current, agentId);
        if (abandonRef.current) {
          abandonRef.current = false;
          // A leave-flush already sent this canvas. Keep a change that belongs
          // to the canvas now on screen; drop a rerun that was only for the
          // one we just left.
          if (pendingCanvasRef.current !== idRef.current) {
            rerunRef.current = false;
            pendingRef.current = false;
          }
          return;
        }
        const live = useGraphStore.getState();
        if (live.canvasLoadEpoch !== epoch || idRef.current !== agentId) {
          // The next canvas already owns the store. Drop this attempt instead
          // of writing its graph, or an empty one, under the previous id.
          const editedAfterReset =
            pendingCanvasRef.current === idRef.current &&
            pendingEpochRef.current === live.canvasLoadEpoch &&
            revisionRef.current !== revision;
          if (!editedAfterReset) pendingRef.current = false;
          return;
        }
        if (revisionRef.current !== revision) {
          rerunRef.current = true;
          continue;
        }
        if (emptyStoreWouldClobber(queryClientRef.current, agentId)) {
          pendingRef.current = false;
          return;
        }
        const seen = canvasBackgroundKey(live.canvasBackground);
        pendingRef.current = false;
        const result = await saveRef.current(
          undefined,
          undefined,
          undefined,
          true,
        );
        if (result?.code !== 0) {
          if (revisionRef.current === revision) pendingRef.current = true;
          return;
        }
        const after = useGraphStore.getState();
        if (
          after.canvasLoadEpoch === epoch &&
          canvasBackgroundKey(after.canvasBackground) !== seen
        ) {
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

  // Declared before the ref update so cleanup still sees the previous canvas.
  useLayoutEffect(() => {
    return () => {
      window.clearTimeout(timerRef.current);
      if (!pendingRef.current) return;
      const client = queryClientRef.current;
      const agentId = idRef.current;
      if (emptyStoreWouldClobber(client, agentId)) {
        pendingRef.current = false;
        if (runningRef.current) abandonRef.current = true;
        return;
      }
      if (savesAreBusy(client, agentId)) {
        // Let the in-flight save finish, then write. A second body now would
        // put the previous conversation variables back.
        if (!runningRef.current) void persist();
        return;
      }
      // Another save is not in flight, so the cache already has the latest
      // variables. Build the DSL now, before the next canvas clears the store.
      pendingRef.current = false;
      if (runningRef.current) abandonRef.current = true;
      void saveRef.current(undefined, undefined, undefined, true);
    };
  }, [id, persist]);

  useLayoutEffect(() => {
    saveRef.current = saveGraph;
    idRef.current = id;
    queryClientRef.current = queryClient;
  }, [id, queryClient, saveGraph]);

  return useCallback(
    (next: CanvasBackgroundSetting) => {
      revisionRef.current += 1;
      pendingCanvasRef.current = idRef.current;
      pendingEpochRef.current = useGraphStore.getState().canvasLoadEpoch;
      useGraphStore.getState().setCanvasBackground(next);
      pendingRef.current = true;
      window.clearTimeout(timerRef.current);
      timerRef.current = window.setTimeout(() => {
        void persist();
      }, 250);
    },
    [persist],
  );
}
