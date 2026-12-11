import {
  applyCanvasBackground,
  useDraftCanvasBackground,
} from '@/components/canvas/canvas-background';
import { useFetchAgent } from '@/hooks/use-agent-request';
import { useCallback } from 'react';
import { useParams } from 'react-router';
import useGraphStore from '../store';
import { downloadDsl } from '../utils/download-dsl';
import { exportDsl } from '../utils/dsl-bridge';

export const useHandleExportJsonFile = () => {
  const { id } = useParams();
  const { data } = useFetchAgent();

  const handleExportJson = useCallback(() => {
    const { nodes, edges } = useGraphStore.getState();
    const setting = id
      ? useDraftCanvasBackground.getState().settings[id]
      : undefined;
    const exported = exportDsl(nodes, edges, data?.dsl ?? {});
    const full = setting ? applyCanvasBackground(exported, setting) : exported;
    downloadDsl(full, data.title);
  }, [data?.dsl, data.title, id]);

  return {
    handleExportJson,
  };
};
