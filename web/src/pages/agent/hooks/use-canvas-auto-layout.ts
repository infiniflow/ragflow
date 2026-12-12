import { useStore, useStoreApi } from '@xyflow/react';
import { useCallback, useEffect, useRef } from 'react';
import { useParams } from 'react-router';
import useGraphStore from '../store';
import {
  type CanvasLayoutNode,
  layoutCanvasNodes,
} from '../utils/canvas-auto-layout';
import { useCanvasEdgeRoute } from '../utils/canvas-edge-route';

type GraphSnapshot = {
  nodes: Array<{
    id: string;
    position: { x: number; y: number };
    parentId?: string;
    width?: number | null;
    height?: number | null;
    measured?: { width?: number | null; height?: number | null } | null;
  }>;
  edges: Array<{
    id?: string;
    source: string;
    target: string;
    sourceHandle?: string | null;
  }>;
};

export function canvasGraphRevision(state: GraphSnapshot): string {
  const nodes = state.nodes
    .map(
      (node) =>
        `${node.id}:${node.position.x}:${node.position.y}:${node.parentId ?? ''}:${node.width ?? ''}:${node.height ?? ''}:${node.measured?.width ?? ''}:${node.measured?.height ?? ''}`,
    )
    .join('|');
  const edges = state.edges
    .map(
      (edge) =>
        `${edge.id ?? ''}:${edge.source}:${edge.target}:${edge.sourceHandle ?? ''}`,
    )
    .join('|');
  return `${nodes}#${edges}`;
}

export function layoutResultIsCurrent(
  captured: { canvasId: string | undefined; revision: string },
  current: { canvasId: string | undefined; revision: string },
): boolean {
  return (
    captured.canvasId === current.canvasId &&
    captured.revision === current.revision
  );
}

function isTypingTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  return (
    tag === 'INPUT' ||
    tag === 'TEXTAREA' ||
    tag === 'SELECT' ||
    target.isContentEditable
  );
}

export function useCanvasAutoLayout(enabled = true): () => void {
  const { id: canvasId } = useParams();
  const nodesDraggable = useStore((state) => state.nodesDraggable);
  const interactive = enabled && nodesDraggable;
  const flowStore = useStoreApi();
  const busy = useRef(false);
  const queued = useRef(false);
  const generation = useRef(0);

  useEffect(() => {
    return () => {
      generation.current += 1;
    };
  }, [canvasId]);

  const arrange = useCallback(() => {
    if (!interactive) return;
    if (busy.current) {
      queued.current = true;
      return;
    }
    const run = async () => {
      busy.current = true;
      try {
        do {
          queued.current = false;
          const token = generation.current;
          const state = useGraphStore.getState();
          const revision = canvasGraphRevision(state);
          const lookup = flowStore.getState().nodeLookup;
          const updates = await layoutCanvasNodes({
            nodes: state.nodes.map((node) => {
              const bounds = lookup.get(node.id)?.internals?.handleBounds;
              const handles = [
                ...(bounds?.target ?? []).map((handle) => ({
                  id: handle.id ?? 'end',
                  type: 'target' as const,
                  y: handle.y,
                })),
                ...(bounds?.source ?? []).map((handle) => ({
                  id: handle.id ?? 'start',
                  type: 'source' as const,
                  y: handle.y,
                })),
              ];
              return {
                ...node,
                handles: handles.length > 0 ? handles : undefined,
              } as CanvasLayoutNode;
            }),
            edges: state.edges,
            selectedNodeIds: state.selectedNodeIds,
            layout: {
              ...useCanvasEdgeRoute.getState().settings,
              algorithm: 'elk',
              direction: 'LR',
              route: 'bezier',
            },
          });
          if (generation.current !== token) return;
          const latest = useGraphStore.getState();
          if (
            !layoutResultIsCurrent(
              { canvasId, revision },
              { canvasId, revision: canvasGraphRevision(latest) },
            )
          ) {
            if (queued.current) continue;
            return;
          }
          if (updates.size === 0) continue;
          useGraphStore.getState().setNodes(
            latest.nodes.map((node) => {
              const update = updates.get(node.id);
              if (!update) return node;
              if (update.width === undefined || update.height === undefined) {
                return {
                  ...node,
                  position: { x: update.x, y: update.y },
                };
              }
              return {
                ...node,
                position: { x: update.x, y: update.y },
                width: update.width,
                height: update.height,
                measured: {
                  ...node.measured,
                  width: update.width,
                  height: update.height,
                },
              };
            }),
          );
        } while (queued.current);
      } finally {
        busy.current = false;
      }
    };
    void run();
  }, [canvasId, flowStore, interactive]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!interactive) return;
      if (event.repeat || event.ctrlKey || event.metaKey) return;
      if (!event.shiftKey || !event.altKey || event.code !== 'KeyT') return;
      if (isTypingTarget(event.target)) return;
      if (
        event.target instanceof Element &&
        event.target.closest('[role="dialog"], [role="alertdialog"]')
      ) {
        return;
      }
      event.preventDefault();
      arrange();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [arrange, interactive]);

  return arrange;
}
