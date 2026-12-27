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

import { Operator } from '@/constants/agent';
import { RAGFlowNodeType } from '@/interfaces/database/agent';
import { Edge } from '@xyflow/react';

// Structural nodes that legitimately have no edges.
const OrphanExemptOperators: string[] = [
  Operator.Begin,
  Operator.Note,
  Operator.Placeholder,
  Operator.IterationStart,
  Operator.LoopStart,
  Operator.ExitLoop,
];

// References always use `begin@key` even when the Begin node's id is a legacy
// one (`begin:0`), so the node is looked up by label. The pipeline (dataflow)
// canvas names its entry node `File` instead of `Begin` — same structural
// anchor, different label. A memory pipeline has no File: its entry node is
// MemoryMessage.
export function findBeginNode(
  nodes: RAGFlowNodeType[],
): RAGFlowNodeType | undefined {
  return nodes.find(
    (x) =>
      x.data?.label === Operator.Begin ||
      x.data?.label === Operator.File ||
      x.data?.label === Operator.MemoryMessage,
  );
}

export function buildBeginInputKeys(
  beginNode: RAGFlowNodeType | undefined,
): Set<string> {
  return new Set(Object.keys(beginNode?.data?.form?.inputs ?? {}));
}

/**
 * Orphan = outside the Begin node's connected component. Edges alone are not
 * enough: a group of nodes wired to each other (e.g. Agent -> Agent_1) has
 * incident edges yet is unreachable from Begin. Iteration/Loop children are
 * only linked to their container by `parentId` — outer edges terminate at the
 * container — so containment counts as connectivity too. The graph is walked
 * undirected: any component detached from Begin, single node or a group, is
 * orphan regardless of edge direction. The anchor itself is always part of
 * its own component, so it keeps the edges-only rule: an entry node with no
 * edges at all (an empty pipeline) is still flagged.
 */
export function collectOrphanNodeIds(
  nodes: RAGFlowNodeType[],
  edges: Edge[],
): Set<string> {
  const beginNode = findBeginNode(nodes);
  const connectedNodeIds = new Set<string>();
  for (const edge of edges) {
    connectedNodeIds.add(edge.source);
    connectedNodeIds.add(edge.target);
  }

  const neighbors = new Map<string, string[]>();
  const link = (a?: string, b?: string) => {
    if (!a || !b || a === b) {
      return;
    }
    if (!neighbors.has(a)) {
      neighbors.set(a, []);
    }
    neighbors.get(a)!.push(b);
    if (!neighbors.has(b)) {
      neighbors.set(b, []);
    }
    neighbors.get(b)!.push(a);
  };
  for (const edge of edges) {
    link(edge.source, edge.target);
  }
  for (const node of nodes) {
    link(node.id, node.parentId);
  }

  let beginComponentIds: Set<string> | undefined;
  if (beginNode) {
    beginComponentIds = new Set([beginNode.id]);
    const stack = [beginNode.id];
    while (stack.length) {
      const current = stack.pop()!;
      for (const next of neighbors.get(current) ?? []) {
        if (!beginComponentIds.has(next)) {
          beginComponentIds.add(next);
          stack.push(next);
        }
      }
    }
  }

  const orphanNodeIds = new Set<string>();
  for (const node of nodes) {
    const label = node.data?.label;
    if (!label || OrphanExemptOperators.includes(label)) {
      continue;
    }
    const orphan =
      beginComponentIds && node.id !== beginNode?.id
        ? !beginComponentIds.has(node.id)
        : !connectedNodeIds.has(node.id);
    if (orphan) {
      orphanNodeIds.add(node.id);
    }
  }
  return orphanNodeIds;
}
