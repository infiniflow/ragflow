import {
  CanvasBackgroundSetting,
  canvasBackgroundFromDsl,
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
  const draftAgentId = useDraftCanvasBackground((state) => state.agentId);
  const draftSetting = useDraftCanvasBackground((state) => state.setting);

  useLayoutEffect(() => {
    if (!id || data?.id !== id || !data.dsl) return;
    const fromServer = canvasBackgroundFromDsl(data.dsl);
    useDraftCanvasBackground.getState().setSetting(id, fromServer);
    writeStoredCanvasBackground(id, fromServer);
  }, [data, id]);

  const setting =
    draftAgentId === id && draftSetting
      ? draftSetting
      : (readStoredCanvasBackground(id) ?? { mode: 'default' as const });

  const update = useCallback(
    (next: CanvasBackgroundSetting) => {
      if (!id || data?.id !== id || !data.title) return;
      const store = useDraftCanvasBackground.getState();
      const previous =
        store.agentId === id
          ? store.setting
          : canvasBackgroundFromDsl(data.dsl);
      store.setSetting(id, next);
      writeStoredCanvasBackground(id, next);
      return saveGraph(undefined, undefined, undefined, true).then(
        (response) => {
          const latest = useDraftCanvasBackground.getState();
          if (
            response?.code !== 0 &&
            latest.agentId === id &&
            sameBackground(latest.setting, next)
          ) {
            latest.setSetting(id, previous);
            if (previous) writeStoredCanvasBackground(id, previous);
          }
          return response;
        },
        (error: unknown) => {
          const latest = useDraftCanvasBackground.getState();
          if (latest.agentId === id && sameBackground(latest.setting, next)) {
            latest.setSetting(id, previous);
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
