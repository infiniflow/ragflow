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

import { Edge, Node } from '@xyflow/react';
import { NodeHandleId, Operator } from '../constant';

export const buildComponentDownstreamOrUpstream = (
  edges: Edge[],
  node: Node,
  isBuildDownstream = true,
) => {
  if (!isBuildDownstream) {
    return edges
      .filter((edge) => edge.target === node.id)
      .map((edge) => edge.source);
  }

  const isAgent = node.data.label === Operator.Agent;
  return edges
    .filter((edge) => {
      if (edge.source !== node.id) return false;
      if (!isAgent) return true;

      // Agent tools, sub-agents and exception routes are serialized separately.
      return (
        edge.sourceHandle !== NodeHandleId.AgentException &&
        !edge.target.startsWith(Operator.Tool) &&
        !(
          edge.target.startsWith(Operator.Agent) &&
          edge.targetHandle === NodeHandleId.AgentTop
        )
      );
    })
    .map((edge) => edge.target);
};

export function filterTargetsBySourceHandleId(edges: Edge[], handleId: string) {
  return edges.filter((x) => x.sourceHandle === handleId).map((x) => x.target);
}

export function isBottomSubAgent(edges: Edge[], nodeId?: string) {
  const edge = edges.find(
    (x) => x.target === nodeId && x.targetHandle === NodeHandleId.AgentTop,
  );
  return !!edge;
}

export function hasSubAgentOrTool(edges: Edge[], nodeId?: string) {
  const edge = edges.find(
    (x) =>
      x.source === nodeId &&
      (x.sourceHandle === NodeHandleId.Tool ||
        x.sourceHandle === NodeHandleId.AgentBottom),
  );
  return !!edge;
}

export function hasSubAgent(edges: Edge[], nodeId?: string) {
  const edge = edges.find(
    (x) => x.source === nodeId && x.sourceHandle === NodeHandleId.AgentBottom,
  );
  return !!edge;
}

export const isEdgeEqual = (previous: Edge, current: Edge) =>
  previous.source === current.source &&
  previous.target === current.target &&
  previous.sourceHandle === current.sourceHandle;

export function mapEdgeMouseEvent(
  edges: Edge[],
  edgeId: string,
  isHovered: boolean,
) {
  const nextEdges = edges.map((element) =>
    element.id === edgeId
      ? {
          ...element,
          data: {
            ...element.data,
            isHovered,
          },
        }
      : element,
  );

  return nextEdges;
}
