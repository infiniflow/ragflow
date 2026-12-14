import { useStore, useStoreApi } from '@xyflow/react';
import { useCallback, useEffect, useRef } from 'react';
import { useParams } from 'react-router';
import useGraphStore from '../store';
import { autoLayout } from '../utils/canvas-tidy-layout';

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
          const selected = new Set(state.selectedNodeIds ?? []);
          const partial =
            selected.size > 0 &&
            state.nodes.some((node) => !selected.has(node.id));
          const laidOut = autoLayout(
            partial
              ? state.nodes.filter((node) => selected.has(node.id))
              : state.nodes,
            partial
              ? state.edges.filter(
                  (edge) =>
                    selected.has(edge.source) && selected.has(edge.target),
                )
              : state.edges,
            (nodeId, handleId) => {
              const sources =
                lookup.get(nodeId)?.internals?.handleBounds?.source ?? [];
              const wanted = handleId || 'start';
              const handle =
                sources.find((item) => (item.id ?? 'start') === wanted) ??
                sources[0];
              return handle?.y ?? 0;
            },
          );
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
          const nextById = new Map(laidOut.map((node) => [node.id, node]));
          useGraphStore
            .getState()
            .setNodes(
              latest.nodes.map((node) => nextById.get(node.id) ?? node),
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
