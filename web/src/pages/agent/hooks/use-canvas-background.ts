import { canvasBackgroundKey } from '@/components/canvas/canvas-background';
import message from '@/components/ui/message';
import { canvasDraftEpoch } from '@/hooks/canvas-draft-queue';
import { AgentApiAction, AgentKeys } from '@/hooks/use-agent-request';
import { CanvasBackgroundSetting, DSL } from '@/interfaces/database/agent';
import i18n from '@/locales/config';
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

const DepartureReadAttempts = 4;
const DepartureRetryDelay = 250;

type RememberedDeparture = {
  setting: CanvasBackgroundSetting;
  generation: number;
};

// The color already handed to a save request. Reopening the canvas before that
// request commits must show this color, not the older detail cache.
type SubmittedBackground = {
  setting: CanvasBackgroundSetting;
  editAtSubmit: number;
  revisionAtSubmit: number;
  settled: boolean;
};

// A failed leave keeps the chosen background until that canvas is opened again.
// Each write bumps a per-canvas generation so an older save cannot erase it.
const unfinishedDeparture = new Map<string, RememberedDeparture>();
const departureGeneration = new Map<string, number>();
const submittedBackground = new Map<string, SubmittedBackground>();

function currentDepartureGeneration(canvasId: string) {
  return departureGeneration.get(canvasId) ?? 0;
}

function bumpDepartureGeneration(canvasId: string) {
  const generation = currentDepartureGeneration(canvasId) + 1;
  departureGeneration.set(canvasId, generation);
  return generation;
}

function rememberDeparture(canvasId: string, setting: CanvasBackgroundSetting) {
  const generation = bumpDepartureGeneration(canvasId);
  unfinishedDeparture.set(canvasId, { setting: { ...setting }, generation });
}

function finishDeparture(
  canvasId: string,
  generation: number,
  setting: CanvasBackgroundSetting,
  saved: boolean,
) {
  if (currentDepartureGeneration(canvasId) !== generation) return;
  if (saved) {
    unfinishedDeparture.delete(canvasId);
    return;
  }
  unfinishedDeparture.set(canvasId, { setting: { ...setting }, generation });
}

export function resetDepartingBackgroundForTests() {
  unfinishedDeparture.clear();
  departureGeneration.clear();
  submittedBackground.clear();
}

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
  const mountedRef = useRef(false);
  const sessionRef = useRef(0);
  const canvasRevisionRef = useRef(new Map<string, number>());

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
        const ownedGeneration = agentId
          ? currentDepartureGeneration(agentId)
          : 0;
        const editAtSubmit = live.canvasBackgroundEdit ?? 0;
        const chosenBackground = { ...live.canvasBackground };
        if (agentId) {
          submittedBackground.set(agentId, {
            setting: chosenBackground,
            editAtSubmit,
            revisionAtSubmit: revision,
            settled: false,
          });
        }
        pendingRef.current = false;
        const result = await saveRef.current(
          undefined,
          undefined,
          undefined,
          true,
          undefined,
          {
            omitTitle: true,
            backgroundOnly: true,
            canvasBackground: chosenBackground,
          },
        );
        if (result?.code !== 0) {
          if (agentId) submittedBackground.delete(agentId);
          if (
            revisionRef.current === revision &&
            agentId &&
            currentDepartureGeneration(agentId) === ownedGeneration
          ) {
            pendingRef.current = true;
            unfinishedDeparture.set(agentId, {
              setting: { ...live.canvasBackground },
              generation: ownedGeneration,
            });
          }
          return;
        }
        if (
          agentId &&
          currentDepartureGeneration(agentId) === ownedGeneration
        ) {
          unfinishedDeparture.delete(agentId);
        }
        const submitted = agentId
          ? submittedBackground.get(agentId)
          : undefined;
        if (
          agentId &&
          submitted &&
          submitted.editAtSubmit === editAtSubmit &&
          submitted.revisionAtSubmit === revision
        ) {
          const open = useGraphStore.getState();
          const sameCanvas =
            open.canvasLoadEpoch === epoch && idRef.current === agentId;
          if (sameCanvas && (open.canvasBackgroundEdit ?? 0) === editAtSubmit) {
            open.acknowledgeCanvasBackground(editAtSubmit);
            submittedBackground.delete(agentId);
          } else if (
            sameCanvas &&
            (open.canvasBackgroundEdit ?? 0) !== editAtSubmit
          ) {
            submittedBackground.delete(agentId);
          } else {
            submittedBackground.set(agentId, { ...submitted, settled: true });
          }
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
    const session = ++sessionRef.current;
    idRef.current = id;
    mountedRef.current = true;
    const revisionAtEntry = canvasRevisionRef.current.get(id ?? '') ?? 0;
    if (id && submittedBackground.has(id)) {
      const submittedAtEntry = submittedBackground.get(id);
      window.setTimeout(() => {
        if (
          !mountedRef.current ||
          idRef.current !== id ||
          sessionRef.current !== session ||
          !submittedAtEntry
        ) {
          return;
        }
        const current = submittedBackground.get(id);
        if (!current) return;
        if (
          (canvasRevisionRef.current.get(id) ?? 0) !== current.revisionAtSubmit
        ) {
          submittedBackground.delete(id);
          return;
        }
        const held = useGraphStore
          .getState()
          .holdSubmittedCanvasBackground(current.setting, current.editAtSubmit);
        if (!held) {
          submittedBackground.delete(id);
          return;
        }
        if (current.settled) {
          useGraphStore
            .getState()
            .acknowledgeCanvasBackground(current.editAtSubmit);
          submittedBackground.delete(id);
        }
      }, 0);
    }
    if (id && unfinishedDeparture.has(id)) {
      window.setTimeout(() => {
        if (
          !mountedRef.current ||
          idRef.current !== id ||
          sessionRef.current !== session ||
          (canvasRevisionRef.current.get(id) ?? 0) !== revisionAtEntry ||
          !unfinishedDeparture.has(id)
        ) {
          return;
        }
        const remembered = unfinishedDeparture.get(id);
        if (!remembered) return;
        pendingCanvasRef.current = id;
        pendingEpochRef.current = useGraphStore.getState().canvasLoadEpoch;
        useGraphStore.getState().setCanvasBackground(remembered.setting);
        pendingRef.current = true;
        void persist();
      }, 0);
    }
    return () => {
      mountedRef.current = false;
      window.clearTimeout(timerRef.current);
      detailRetryRef.current?.();
      detailRetryRef.current = undefined;
      if (!pendingRef.current) return;
      const client = queryClientRef.current;
      const leavingId = idRef.current;
      const sessionAtLeave = session;
      const revisionAtLeave = leavingId
        ? (canvasRevisionRef.current.get(leavingId) ?? 0)
        : 0;
      const live = useGraphStore.getState();
      if (
        !canvasGraphIsApplied(live.canvasLoadEpoch, live.canvasAppliedEpoch)
      ) {
        // The graph is still the empty placeholder. Do not save it, but keep
        // the color so the next open of this canvas can write it.
        if (leavingId) {
          rememberDeparture(leavingId, live.canvasBackground);
        }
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
      const generation = leavingId ? bumpDepartureGeneration(leavingId) : 0;
      const expectedDraftEpoch = leavingId ? canvasDraftEpoch(leavingId) : 0;
      if (leavingId) {
        // Reentry reads this map while the leave save is still in flight.
        // Record this departure's color now so an older remembered color
        // cannot replace it.
        unfinishedDeparture.set(leavingId, {
          setting: { ...canvasBackground },
          generation,
        });
      }
      pendingRef.current = false;
      if (runningRef.current) abandonRef.current = true;
      // A new mounted session of this same canvas. Unmount leaves the ref
      // pointing here too, so a mounted session is required.
      const returnedToCanvas = () =>
        mountedRef.current &&
        idRef.current === leavingId &&
        sessionRef.current !== sessionAtLeave;
      const restoreOnReturn = () => {
        if (!leavingId || !returnedToCanvas()) return;
        // Only a newer choice on this canvas blocks restoration. A choice on
        // another canvas uses its own revision and must not drop this one.
        if (
          (canvasRevisionRef.current.get(leavingId) ?? 0) !== revisionAtLeave
        ) {
          return;
        }
        pendingCanvasRef.current = leavingId;
        pendingEpochRef.current = useGraphStore.getState().canvasLoadEpoch;
        useGraphStore.getState().setCanvasBackground(canvasBackground);
        pendingRef.current = true;
        void persist();
      };
      void (async () => {
        await waitForSettledSaves(client, leavingId);
        if (!leavingId) return;
        if (returnedToCanvas()) {
          restoreOnReturn();
          return;
        }
        let dsl: DSL | undefined;
        for (let attempt = 0; attempt < DepartureReadAttempts; attempt += 1) {
          if (attempt > 0) await delay(DepartureRetryDelay);
          if (returnedToCanvas()) {
            restoreOnReturn();
            return;
          }
          dsl = await loadDepartingCanvasDsl(leavingId);
          if (dsl) break;
        }
        if (returnedToCanvas()) {
          restoreOnReturn();
          return;
        }
        if (!dsl) {
          finishDeparture(leavingId, generation, canvasBackground, false);
          message.error(i18n.t('flow.canvasBackgroundSaveFailed'));
          return;
        }
        const result = await save(
          nodes,
          undefined,
          undefined,
          true,
          undefined,
          {
            edges,
            canvasBackground,
            dsl,
            omitTitle: true,
            expectedDraftEpoch,
          },
        );
        const saved = !!result && result.code === 0;
        finishDeparture(leavingId, generation, canvasBackground, saved);
        if (!saved) message.error(i18n.t('flow.canvasBackgroundSaveFailed'));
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
      if (idRef.current) {
        const previous = canvasRevisionRef.current.get(idRef.current) ?? 0;
        canvasRevisionRef.current.set(idRef.current, previous + 1);
        submittedBackground.delete(idRef.current);
      }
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
