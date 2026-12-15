import { CanvasBackgroundSetting, IGraph } from '@/interfaces/database/agent';
import { useCallback } from 'react';
import useGraphStore from '../store';

export type GraphLoad = IGraph & {
  canvasBackground?: CanvasBackgroundSetting;
  replaceCanvasBackground?: boolean;
};

export const useSetGraphInfo = () => {
  const setEdges = useGraphStore((state) => state.setEdges);
  const setNodes = useGraphStore((state) => state.setNodes);
  const resetCanvasBackground = useGraphStore(
    (state) => state.resetCanvasBackground,
  );
  const adoptServerCanvasBackground = useGraphStore(
    (state) => state.adoptServerCanvasBackground,
  );
  const markCanvasApplied = useGraphStore((state) => state.markCanvasApplied);
  const setGraphInfo = useCallback(
    ({
      nodes = [],
      edges = [],
      canvasBackground,
      replaceCanvasBackground,
    }: GraphLoad) => {
      setNodes(nodes);
      setEdges(edges);
      if (replaceCanvasBackground) {
        resetCanvasBackground();
        return;
      }
      if (canvasBackground !== undefined) {
        adoptServerCanvasBackground(canvasBackground);
      }
      markCanvasApplied();
    },
    [
      adoptServerCanvasBackground,
      markCanvasApplied,
      resetCanvasBackground,
      setEdges,
      setNodes,
    ],
  );
  return setGraphInfo;
};
