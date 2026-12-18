/*
 *  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
 *
 *  Licensed under the Apache License, Version 2.0 (the "License");
 *  you may not use this file except in compliance with the License.
 *  You may obtain a copy of the License at
 *
 *      http://www.apache.org/licenses/LICENSE-2.0
 *
 *  Unless required by applicable law or agreed to in writing, software
 *  distributed under the License is distributed on an "AS IS" BASIS,
 *  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 *  See the License for the specific language governing permissions and
 *  limitations under the License.
 */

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
