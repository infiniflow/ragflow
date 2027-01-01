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
import { useFetchAgent } from '@/hooks/use-agent-request';
import { useEffect, useLayoutEffect } from 'react';
import { useParams } from 'react-router';
import { dslToGraph } from '../utils/dsl-bridge';
import { useSetGraphInfo } from './use-set-graph';

export const useFetchDataOnMount = () => {
  const { id } = useParams();
  const { loading, data, refetch } = useFetchAgent();
  const setGraphInfo = useSetGraphInfo();

  // The graph store outlives a route transition. Empty it before retrieval
  // nodes mount for the next agent, so they cannot query the previous agent's
  // dataset ids while the new detail request is pending.
  useLayoutEffect(() => {
    if (id) {
      setGraphInfo({ nodes: [], edges: [], replaceCanvasBackground: true });
    }
  }, [id, setGraphInfo]);

  useEffect(() => {
    if (!data?.dsl) {
      return;
    }
    setGraphInfo({
      ...dslToGraph(data.dsl),
      canvasBackground: parseCanvasBackground(data.dsl.canvasBackground),
    });
  }, [setGraphInfo, data]);

  useEffect(() => {
    refetch();
  }, [refetch]);

  return { loading, flowDetail: data };
};
