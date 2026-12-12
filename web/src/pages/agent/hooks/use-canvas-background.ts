import {
  CanvasBackgroundSetting,
  canvasBackgroundFromDsl,
  consumeCanvasDraftRestored,
  readStoredCanvasBackground,
  useDraftCanvasBackground,
  writeStoredCanvasBackground,
} from '@/components/canvas/canvas-background';
import { useFetchAgent } from '@/hooks/use-agent-request';
import { useCallback, useLayoutEffect } from 'react';
import { useParams } from 'react-router';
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
    if (!restored && state.held[id]) {
      if (sameBackground(state.settings[id], fromServer)) {
        state.releaseHold(id);
        writeStoredCanvasBackground(id, fromServer);
      }
      return;
    }
    state.setSetting(id, fromServer);
    state.releaseHold(id);
    writeStoredCanvasBackground(id, fromServer);
  }, [data, id]);

  const setting =
    draftSetting ??
    readStoredCanvasBackground(id) ??
    ({ mode: 'default' } as const);

  const update = useCallback(
    (next: CanvasBackgroundSetting) => {
      if (!id || data?.id !== id || !data.title) return;
      const store = useDraftCanvasBackground.getState();
      const previous = store.settings[id] ?? canvasBackgroundFromDsl(data.dsl);
      store.setSetting(id, next);
      store.hold(id);
      writeStoredCanvasBackground(id, next);
      return saveGraph(undefined, undefined, undefined, true).then(
        (response) => {
          const latest = useDraftCanvasBackground.getState();
          if (
            response?.code !== 0 &&
            latest.held[id] &&
            sameBackground(latest.settings[id], next)
          ) {
            latest.setSetting(id, previous);
            latest.releaseHold(id);
            if (previous) writeStoredCanvasBackground(id, previous);
          }
          return response;
        },
        (error: unknown) => {
          const latest = useDraftCanvasBackground.getState();
          if (latest.held[id] && sameBackground(latest.settings[id], next)) {
            latest.setSetting(id, previous);
            latest.releaseHold(id);
            if (previous) writeStoredCanvasBackground(id, previous);
          }
          throw error;
        },
      );
    },
    [data, id, saveGraph],
  );

  return { setting, update };
}
