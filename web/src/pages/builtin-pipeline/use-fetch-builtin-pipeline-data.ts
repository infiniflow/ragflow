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

import { parseCanvasBackground } from '@/components/canvas/canvas-background';
import { useFetchPipelineDslByPipelineId } from '@/hooks/use-agent-request';
import { DSL } from '@/interfaces/database/agent';
import { useEffect, useLayoutEffect } from 'react';
import { useParams } from 'react-router';
import { useSetGraphInfo } from '../agent/hooks/use-set-graph';
import useGraphStore from '../agent/store';
import { dslToGraph } from '../agent/utils/dsl-bridge';

// Loads a built-in pipeline's DSL into the shared graph store for the
// read-only canvas. Mirrors useFetchDataOnMount (editing canvas) but sources
// the DSL from the built-in pipeline endpoint instead of a user agent.
export const useFetchBuiltinPipelineDataOnMount = () => {
  const { id } = useParams();
  const { dsl, loading } = useFetchPipelineDslByPipelineId(id, undefined, true);
  const setGraphInfo = useSetGraphInfo();
  const setClickedNodeId = useGraphStore((state) => state.setClickedNodeId);

  // The graph store outlives a route transition. Empty it before nodes mount
  // so nothing from a previously opened canvas leaks into this one.
  useLayoutEffect(() => {
    if (id) {
      setGraphInfo({ nodes: [], edges: [], replaceCanvasBackground: true });
    }
  }, [id, setGraphInfo]);

  useEffect(() => {
    if (!dsl?.graph) {
      return;
    }
    setGraphInfo({
      ...dslToGraph(dsl as DSL),
      canvasBackground: parseCanvasBackground((dsl as DSL).canvasBackground),
    });
  }, [setGraphInfo, dsl]);

  // The store is a module-level singleton shared with the editing canvas:
  // leave it empty on the way out, and drop the clicked-node pointer so a
  // stale form-sheet target cannot survive the page switch.
  useEffect(() => {
    return () => {
      setGraphInfo({ nodes: [], edges: [], replaceCanvasBackground: true });
      setClickedNodeId('');
    };
  }, [setGraphInfo, setClickedNodeId]);

  return { loading };
};
