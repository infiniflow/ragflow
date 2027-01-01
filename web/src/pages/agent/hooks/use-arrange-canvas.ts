import { useStoreApi } from '@xyflow/react';
import { useCallback, useEffect } from 'react';
import useGraphStore from '../store';
import { arrangeCanvas } from '../utils/canvas-arrange';

type HandleBound = { id?: string | null; y: number };

function isTypingTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  return tag === 'INPUT' || tag === 'TEXTAREA' || target.isContentEditable;
}

function focusInDialog(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false;
  return target.closest('[role="dialog"], [role="alertdialog"]') !== null;
}

export function isTidyShortcut(
  event: KeyboardEvent,
  readOnly: boolean,
): boolean {
  if (readOnly || event.repeat) return false;
  if (!event.shiftKey || !event.altKey || event.ctrlKey || event.metaKey)
    return false;
  if (event.code !== 'KeyT') return false;
  if (isTypingTarget(event.target) || focusInDialog(event.target)) return false;
  return true;
}

export function useArrangeCanvas(readOnly: boolean) {
  const nodes = useGraphStore((state) => state.nodes);
  const edges = useGraphStore((state) => state.edges);
  const setNodes = useGraphStore((state) => state.setNodes);
  const store = useStoreApi();

  const tidy = useCallback(() => {
    if (readOnly) return;
    const handleY = (nodeId: string, handleId: string) => {
      const internal = store.getState().nodeLookup.get(nodeId) as
        | {
            internals?: {
              handleBounds?: { source?: HandleBound[] | null } | null;
            };
          }
        | undefined;
      const handle = internal?.internals?.handleBounds?.source?.find(
        (item) => item.id === handleId,
      );
      return handle ? handle.y : undefined;
    };
    setNodes(arrangeCanvas(nodes, edges, { handleY }));
  }, [edges, nodes, readOnly, setNodes, store]);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!isTidyShortcut(event, readOnly)) return;
      event.preventDefault();
      tidy();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [readOnly, tidy]);

  return tidy;
}
