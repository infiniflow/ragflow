import {
  CanvasBackgroundGlobalKey,
  CanvasBackgroundSetting,
  canvasBackgroundFromGlobals,
  readStoredCanvasBackground,
  rememberCanvasBackground,
  writeStoredCanvasBackground,
} from '@/components/canvas/canvas-background';
import {
  AgentKeys,
  useFetchAgent,
  useSaveAgent,
} from '@/hooks/use-agent-request';
import { IFlow } from '@/interfaces/database/agent';
import { useQueryClient } from '@tanstack/react-query';
import { useCallback, useEffect, useMemo, useRef } from 'react';
import { useParams } from 'react-router';
import { useBuildDslData } from './use-build-dsl';

export function useCanvasBackground() {
  const { id } = useParams();
  const { data } = useFetchAgent();
  const { buildDslData } = useBuildDslData();
  const { saveAgent } = useSaveAgent(false, true);
  const queryClient = useQueryClient();
  const pendingSave = useRef(Promise.resolve());
  const loaded = Boolean(data?.id);
  const globals = data?.dsl?.globals;
  const fetched = useMemo(
    () => canvasBackgroundFromGlobals(globals),
    [globals],
  );
  const setting = loaded ? fetched : (readStoredCanvasBackground(id) ?? null);

  useEffect(() => {
    if (!loaded || !id) return;
    writeStoredCanvasBackground(id, fetched);
  }, [fetched, id, loaded]);

  const update = useCallback(
    (next: CanvasBackgroundSetting) => {
      if (!id || !data?.title) return;
      const run = async () => {
        const dsl = buildDslData();
        dsl.globals = {
          ...(dsl.globals ?? {}),
          [CanvasBackgroundGlobalKey]: next,
        };
        writeStoredCanvasBackground(id, next);
        rememberCanvasBackground(id, next);
        const detailKey = AgentKeys.detail(id);
        const previous = queryClient.getQueryData<IFlow>(detailKey);
        queryClient.setQueryData<IFlow>(detailKey, (current) => {
          if (!current?.dsl) return current;
          return {
            ...current,
            dsl: {
              ...current.dsl,
              globals: {
                ...(current.dsl.globals ?? {}),
                [CanvasBackgroundGlobalKey]: next,
              },
            },
          };
        });
        const restore = () => {
          const current = queryClient.getQueryData<IFlow>(detailKey);
          const currentSetting = canvasBackgroundFromGlobals(
            current?.dsl?.globals,
          );
          if (
            currentSetting.mode !== next.mode ||
            currentSetting.color !== next.color ||
            currentSetting.image !== next.image
          ) {
            return;
          }
          queryClient.setQueryData(detailKey, previous);
          const restored = canvasBackgroundFromGlobals(previous?.dsl?.globals);
          writeStoredCanvasBackground(id, restored);
          rememberCanvasBackground(id, restored);
        };
        try {
          const response = await saveAgent({ id, title: data.title, dsl });
          if (response?.code !== 0) restore();
        } catch (error) {
          restore();
          throw error;
        }
      };
      const task = pendingSave.current.then(run, run);
      pendingSave.current = task.then(
        () => undefined,
        () => undefined,
      );
      return task;
    },
    [buildDslData, data, id, queryClient, saveAgent],
  );

  return { setting, update };
}
