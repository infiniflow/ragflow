import {
  CanvasBackgroundSetting,
  canvasBackgroundFromDsl,
  consumeCanvasDraftRestored,
  readStoredCanvasBackground,
  retireCanvasDraftRestore,
  useDraftCanvasBackground,
  writeStoredCanvasBackground,
} from '@/components/canvas/canvas-background';
import { useFetchAgent } from '@/hooks/use-agent-request';
import { useCallback, useLayoutEffect } from 'react';
import { useParams } from 'react-router';
import {
  consumeInstalledRestoreBackground,
  consumeKeepLocalBackground,
  getActiveAgentId,
  graphBelongsToCanvas,
  isCanvasRestoring,
  isDetailOlderThanConfirmed,
  keepLocalBackgroundAfterRestore,
  nextBackgroundAttempt,
  noteConfirmedBackground,
  noteConfirmedDraft,
  readConfirmedBackground,
} from './draft-session';
import { useSaveGraph } from './use-save-graph';

function sameBackground(
  left: CanvasBackgroundSetting | null | undefined,
  right: CanvasBackgroundSetting | null | undefined,
): boolean {
  return (
    left?.mode === right?.mode &&
    left?.color === right?.color &&
    left?.image === right?.image
  );
}

export function useCanvasBackground() {
  const { id } = useParams();
  const { data } = useFetchAgent();
  const { saveGraph } = useSaveGraph(false, true);
  const draftSetting = useDraftCanvasBackground((state) =>
    id ? state.settings[id] : undefined,
  );

  useLayoutEffect(() => {
    if (!id || data?.id !== id || !data.dsl) return;
    const restored = consumeCanvasDraftRestored(id);
    const state = useDraftCanvasBackground.getState();
    const fromServer = canvasBackgroundFromDsl(data.dsl);
    if (restored) {
      if (consumeKeepLocalBackground(id)) return;
      const installed = consumeInstalledRestoreBackground(id) ?? fromServer;
      state.setSetting(id, installed);
      state.releaseHold(id);
      writeStoredCanvasBackground(id, installed);
      noteConfirmedBackground(id, installed);
      return;
    }
    if (state.held[id]) {
      if (sameBackground(state.settings[id], fromServer)) {
        state.releaseHold(id);
        writeStoredCanvasBackground(id, fromServer);
        noteConfirmedBackground(id, fromServer);
      }
      return;
    }
    if (!restored && isDetailOlderThanConfirmed(id, data.update_time)) {
      return;
    }
    state.setSetting(id, fromServer);
    state.releaseHold(id);
    writeStoredCanvasBackground(id, fromServer);
    noteConfirmedBackground(id, fromServer);
  }, [data, id]);

  const setting =
    draftSetting ??
    readStoredCanvasBackground(id) ??
    ({ mode: 'default' } as const);

  const update = useCallback(
    (next: CanvasBackgroundSetting) => {
      if (!id || data?.id !== id || !data.title) {
        return Promise.resolve(undefined);
      }
      const activeId = getActiveAgentId();
      if (activeId && activeId !== id) return Promise.resolve(undefined);
      if (!graphBelongsToCanvas(id) && !isCanvasRestoring(id)) {
        return Promise.resolve(undefined);
      }
      if (isCanvasRestoring(id)) keepLocalBackgroundAfterRestore(id);
      retireCanvasDraftRestore(id);
      const attempt = nextBackgroundAttempt();
      const store = useDraftCanvasBackground.getState();
      store.setSetting(id, next);
      store.hold(id, attempt);
      writeStoredCanvasBackground(id, next);
      const rollback = () => {
        const latest = useDraftCanvasBackground.getState();
        if (
          latest.held[id] !== attempt ||
          !sameBackground(latest.settings[id], next)
        ) {
          return;
        }
        const confirmed =
          readConfirmedBackground(id) ?? canvasBackgroundFromDsl(data.dsl);
        latest.setSetting(id, confirmed);
        latest.releaseHold(id);
        writeStoredCanvasBackground(id, confirmed);
      };
      return Promise.resolve(
        saveGraph(undefined, { canvasBackground: next }, undefined, true),
      ).then(
        (response) => {
          const latest = useDraftCanvasBackground.getState();
          if (response?.code === 0) {
            noteConfirmedBackground(id, next);
            const updateTime = response.data?.update_time;
            if (typeof updateTime === 'number') {
              noteConfirmedDraft(id, updateTime);
            }
            if (latest.held[id] === attempt && typeof updateTime === 'number') {
              latest.releaseHold(id);
            }
          } else if (response?.code !== 0) {
            rollback();
          }
          return response;
        },
        (error: unknown) => {
          rollback();
          throw error;
        },
      );
    },
    [data, id, saveGraph],
  );

  return { setting, update };
}

export function useCanvasHeaderSetting(): CanvasBackgroundSetting {
  const { id } = useParams();
  const draftSetting = useDraftCanvasBackground((state) =>
    id ? state.settings[id] : undefined,
  );
  return draftSetting ?? readStoredCanvasBackground(id) ?? { mode: 'default' };
}
