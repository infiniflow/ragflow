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

import { type IArtifactGraphEntity } from '@/interfaces/database/dataset';
import { cn } from '@/lib/utils';
import escape from 'lodash/escape';
import { memo, useCallback, useEffect, useMemo, useRef } from 'react';
import ForceGraph2D, { type ForceGraphMethods } from 'react-force-graph-2d';
import { GraphEntityCount } from './graph-entity-count';
import { ArtifactGraphLegend } from './graph-legend';
import {
  getNodeColor as defaultGetNodeColor,
  getNodeRadius as defaultGetNodeRadius,
  MinNodeRadius,
  NodeRelSize,
} from './node-style';
import {
  type ArtifactForceGraphProps,
  type ArtifactGraphLink,
  type ArtifactGraphNode,
} from './types';
import { useArtifactGraphData } from './use-artifact-graph-data';
import { useCenterGravity } from './use-center-gravity';
import { useContainerDimensions } from './use-container-dimensions';
import { useGraphHighlight } from './use-graph-highlight';
import { defaultMapNodeToValue } from './utils';

const defaultGetNodeId = (node: IArtifactGraphEntity) => node.slug;
/** Returns the entity description as the default plain-text tooltip. */
const defaultGetNodeLabel = (node: IArtifactGraphEntity) =>
  node.description ?? '';

const nodeCanvasObjectMode = () => 'after' as const;

/**
 * Renders an interactive force graph with configurable node styles and labels.
 * Escapes tooltip text and coordinates zoom-to-fit, hover and pinned-node
 * highlighting, and mapped node-click callbacks.
 */
function ArtifactForceGraph<TNodeValue = IArtifactGraphEntity>({
  data,
  show = true,
  onNodeClick,
  onLinkClick,
  mapNodeToValue = defaultMapNodeToValue as (
    node: IArtifactGraphEntity,
  ) => TNodeValue,
  getNodeId = defaultGetNodeId,
  getNodeColor = defaultGetNodeColor,
  getNodeLabel = defaultGetNodeLabel,
  getNodeRadius = defaultGetNodeRadius,
  highlightNodeId,
  totalEntities,
  returnedEntities,
}: ArtifactForceGraphProps<TNodeValue>) {
  const containerRef = useRef<HTMLDivElement>(null);
  const fgRef = useRef<ForceGraphMethods<ArtifactGraphNode> | undefined>(
    undefined,
  );
  const hasFittedRef = useRef(false);
  const dimensions = useContainerDimensions(containerRef, show);
  const hasDimensions = dimensions.width > 0 && dimensions.height > 0;

  const graphData = useArtifactGraphData({
    data,
    getNodeId,
    getNodeColor,
    getNodeRadius,
  });

  // Resolve the controlled id back to a node object reference (highlighting relies on the node's __neighbors/__links)
  const pinnedNode = useMemo(
    () =>
      highlightNodeId
        ? ((graphData.nodes.find((node) => node.id === highlightNodeId) ??
            null) as ArtifactGraphNode | null)
        : null,
    [graphData, highlightNodeId],
  );

  const {
    handleNodeHover,
    getNodeColor: nodeColor,
    getLinkColor,
    getLinkWidth,
    paintNode,
  } = useGraphHighlight(containerRef, pinnedNode);

  useEffect(() => {
    hasFittedRef.current = false;
  }, [graphData]);

  useCenterGravity(fgRef, hasDimensions);

  const handleEngineStop = useCallback(() => {
    if (!hasFittedRef.current && fgRef.current) {
      fgRef.current.zoomToFit(400);
      hasFittedRef.current = true;
    }
  }, []);

  const handleNodeClick = useCallback(
    (node: IArtifactGraphEntity) => {
      onNodeClick?.(mapNodeToValue(node));
    },
    [onNodeClick, mapNodeToValue],
  );

  const handleLinkClick = useCallback(
    (link: ArtifactGraphLink) => {
      if (!onLinkClick) return;
      const nodeID = (value: unknown): string => {
        if (value && typeof value === 'object') {
          const id = (value as { id?: string }).id;
          return typeof id === 'string' ? id : '';
        }
        return typeof value === 'string' || typeof value === 'number'
          ? String(value)
          : '';
      };
      onLinkClick({
        source: nodeID(link.source),
        target: nodeID(link.target),
        type: link.type,
        source_chunk_ids: link.source_chunk_ids,
      });
    },
    [onLinkClick],
  );

  const nodeVal = useCallback(
    (node: ArtifactGraphNode) => node.__radius ?? MinNodeRadius,
    [],
  );

  /** Escapes plain-text node labels for ForceGraph's HTML tooltip renderer. */
  const getEscapedNodeLabel = useCallback(
    (node: ArtifactGraphNode) => escape(getNodeLabel(node)),
    [getNodeLabel],
  );

  // Empty label hides the tooltip, so relations without a type show nothing
  const getLinkLabel = useCallback(
    (link: ArtifactGraphLink) => link.type ?? '',
    [],
  );

  return (
    <div
      ref={containerRef}
      // `min-w-0` + `overflow-hidden` are load-bearing. ForceGraph writes an
      // explicit pixel width on its canvas, and a flex item's default
      // `min-width: auto` takes its min-content width from that canvas — so
      // without `min-w-0` the column cannot shrink and the canvas overflows
      // over whatever sits beside it (the drift panel), swallowing its clicks.
      // `overflow-hidden` keeps a canvas that has not been re-measured yet
      // inside this box instead of over the neighbour.
      className={cn(
        'relative flex-1 min-h-0 h-full min-w-0 overflow-hidden',
        !show && 'hidden',
      )}
    >
      {hasDimensions && (
        <ForceGraph2D
          ref={fgRef}
          width={dimensions.width}
          height={dimensions.height}
          graphData={graphData}
          nodeRelSize={NodeRelSize}
          nodeColor={nodeColor}
          nodeVal={nodeVal}
          cooldownTicks={100}
          nodeLabel={getEscapedNodeLabel}
          // Redraws are request-driven (engine ticks, pan/zoom, prop changes)
          // rather than a permanent 60fps loop. With the loop left on, every page
          // re-render plus a hot simulation kept the main thread painting and the
          // page stopped answering clicks.
          onEngineStop={handleEngineStop}
          onNodeClick={handleNodeClick}
          onLinkClick={onLinkClick ? handleLinkClick : undefined}
          onNodeHover={handleNodeHover}
          nodeCanvasObject={paintNode}
          nodeCanvasObjectMode={nodeCanvasObjectMode}
          linkColor={getLinkColor}
          linkWidth={getLinkWidth}
          linkLabel={getLinkLabel}
        />
      )}
      <ArtifactGraphLegend
        nodes={graphData.nodes}
        linkCount={graphData.links.length}
      />
      {totalEntities !== undefined && returnedEntities !== undefined && (
        <GraphEntityCount
          totalEntities={totalEntities}
          returnedEntities={returnedEntities}
          className="absolute top-2 right-2 z-10"
        />
      )}
    </div>
  );
}

const MemoizedArtifactForceGraph = memo(ArtifactForceGraph) as <
  TNodeValue = IArtifactGraphEntity,
>(
  props: ArtifactForceGraphProps<TNodeValue>,
) => React.ReactElement;

export { MemoizedArtifactForceGraph as ArtifactForceGraph };
export default MemoizedArtifactForceGraph;
