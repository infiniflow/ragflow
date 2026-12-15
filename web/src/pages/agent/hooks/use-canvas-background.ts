import { canvasBackgroundKey } from '@/components/canvas/canvas-background';
import { AgentApiAction, AgentKeys } from '@/hooks/use-agent-request';
import { CanvasBackgroundSetting } from '@/interfaces/database/agent';
import { QueryClient, useQueryClient } from '@tanstack/react-query';
import { useCallback, useLayoutEffect, useRef } from 'react';
import { useParams } from 'react-router';
import useGraphStore from '../store';
import { loadDepartingCanvasDsl } from './canvas-background-detail';
import {
  canvasGraphIsApplied,
  detailRefreshFailed,
} from './canvas-background-persist';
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

function sameQueryKey(left: readonly unknown[], right: readonly unknown[]) {
  return (
    left.length === right.length &&
    left.every((part, index) => Object.is(part, right[index]))
  );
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
  const detailRetryRef = useRef<(() => void) | undefined>(undefined);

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
        if (
          !canvasGraphIsApplied(live.canvasLoadEpoch, live.canvasAppliedEpoch)
        ) {
          // The store is the empty placeholder from a route change. Keep the
          // choice until the fetched graph lands, then save that loaded canvas.
          pendingRef.current = true;
          window.clearTimeout(timerRef.current);
          timerRef.current = window.setTimeout(() => {
            void persistBackground();
          }, 250);
          return;
        }
        const detailState = queryClientRef.current.getQueryState(
          AgentKeys.detail(agentId),
        );
        if (savesAreBusy(queryClientRef.current, agentId)) {
          rerunRef.current = true;
          continue;
        }
        if (detailRefreshFailed(detailState)) {
          pendingRef.current = true;
          if (agentId && !detailRetryRef.current) {
            const key = AgentKeys.detail(agentId);
            detailRetryRef.current = queryClientRef.current
              .getQueryCache()
              .subscribe((event) => {
                if (event.type !== 'updated') return;
                if (!sameQueryKey(event.query.queryKey, key)) return;
                const state = event.query.state;
                if (
                  state.fetchStatus !== 'idle' ||
                  state.fetchFailureCount > 0
                ) {
                  return;
                }
                detailRetryRef.current?.();
                detailRetryRef.current = undefined;
                if (pendingRef.current && idRef.current === agentId) {
                  void persistBackground();
                }
              });
          }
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
      detailRetryRef.current?.();
      detailRetryRef.current = undefined;
      if (!pendingRef.current) return;
      const client = queryClientRef.current;
      const agentId = idRef.current;
      const live = useGraphStore.getState();
      if (
        !canvasGraphIsApplied(live.canvasLoadEpoch, live.canvasAppliedEpoch)
      ) {
        pendingRef.current = false;
        if (runningRef.current) abandonRef.current = true;
        return;
      }
      // Copy the graph before the next canvas clears the store. The wait below
      // lets an in-flight variable save finish. The graph copy is what gets
      // written, on top of the DSL loaded after that wait.
      const nodes = live.nodes.slice();
      const edges = live.edges.slice();
      const canvasBackground: CanvasBackgroundSetting = {
        ...live.canvasBackground,
      };
      const save = saveRef.current;
      pendingRef.current = false;
      if (runningRef.current) abandonRef.current = true;
      void (async () => {
        await waitForSettledSaves(client, agentId);
        // gcTime is 0, so a settled refetch is not proof the fresh DSL is
        // still in the cache once this editor has no observers. Read that
        // canvas and hand it to the same save. A failed read must not fall
        // back to the DSL this render closed over.
        if (!agentId) return;
        const dsl = await loadDepartingCanvasDsl(agentId);
        if (!dsl) return;
        await save(nodes, undefined, undefined, true, undefined, {
          edges,
          canvasBackground,
          dsl,
        });
      })();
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
