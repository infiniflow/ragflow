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

import {
  CSSProperties,
  PointerEvent as ReactPointerEvent,
  useCallback,
  useEffect,
  useRef,
  useState,
} from "react";

export type PanelOffset = { x: number; y: number };

// Header buttons (Save draft / Publish / Run / ...) are overlaid on the top of
// the canvas, so a dragged panel must stay below them.
export const CANVAS_HEADER_HEIGHT = 84;

type Bounds = { left: number; top: number; right: number; bottom: number };

/**
 * Keeps a panel that currently occupies 
ect inside ounds after moving it
 * by (dx, dy). Returns the clamped delta.
 */
export function clampPanelDelta(
  rect: Bounds,
  bounds: Bounds,
  dx: number,
  dy: number,
): PanelOffset {
  const minDx = bounds.left - rect.left;
  const maxDx = bounds.right - rect.right;
  const minDy = bounds.top - rect.top;
  const maxDy = bounds.bottom - rect.bottom;
  return {
    x: Math.min(Math.max(dx, Math.min(minDx, maxDx)), Math.max(minDx, maxDx)),
    y: Math.min(Math.max(dy, Math.min(minDy, maxDy)), Math.max(minDy, maxDy)),
  };
}

let rememberedOffset: PanelOffset = { x: 0, y: 0 };

/**
 * Dependency-free drag support built on pointer events. Attach handleProps
 * to the drag handle and panelRef / panelStyle to the panel itself.
 * The panel is moved with a CSS transform relative to its default position
 * and clamped to the area of its parent element (below 	opInset).
 */
export function useDraggablePanel<T extends HTMLElement = HTMLDivElement>(
  topInset = CANVAS_HEADER_HEIGHT,
) {
  const panelRef = useRef<T>(null);
  const [offset, setOffset] = useState<PanelOffset>(rememberedOffset);
  const offsetRef = useRef(offset);
  const drag = useRef<{
    pointerId: number;
    startX: number;
    startY: number;
    origin: PanelOffset;
    rect: Bounds;
    bounds: Bounds;
  } | null>(null);

  const update = useCallback((next: PanelOffset) => {
    offsetRef.current = next;
    rememberedOffset = next;
    setOffset(next);
  }, []);

  const onPointerDown = useCallback(
    (event: ReactPointerEvent<HTMLElement>) => {
      if (event.button !== 0) return;
      const panel = panelRef.current;
      const container = panel?.parentElement;
      if (!panel || !container) return;
      // Keep React Flow from starting a pane pan / selection from this gesture.
      event.stopPropagation();
      event.preventDefault();
      const rect = panel.getBoundingClientRect();
      const box = container.getBoundingClientRect();
      drag.current = {
        pointerId: event.pointerId,
        startX: event.clientX,
        startY: event.clientY,
        origin: offsetRef.current,
        rect,
        bounds: {
          left: Math.max(box.left, 0),
          top: Math.max(box.top + topInset, 0),
          right: Math.min(box.right, window.innerWidth),
          bottom: Math.min(box.bottom, window.innerHeight),
        },
      };
      event.currentTarget.setPointerCapture(event.pointerId);
    },
    [topInset],
  );

  const onPointerMove = useCallback(
    (event: ReactPointerEvent<HTMLElement>) => {
      const state = drag.current;
      if (!state || state.pointerId !== event.pointerId) return;
      event.stopPropagation();
      const delta = clampPanelDelta(
        state.rect,
        state.bounds,
        event.clientX - state.startX,
        event.clientY - state.startY,
      );
      update({ x: state.origin.x + delta.x, y: state.origin.y + delta.y });
    },
    [update],
  );

  const endDrag = useCallback((event: ReactPointerEvent<HTMLElement>) => {
    const state = drag.current;
    if (!state || state.pointerId !== event.pointerId) return;
    drag.current = null;
    event.stopPropagation();
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId);
    }
  }, []);

  // Pull the panel back into view when the window shrinks.
  useEffect(() => {
    const onResize = () => {
      const panel = panelRef.current;
      const container = panel?.parentElement;
      if (!panel || !container) return;
      const rect = panel.getBoundingClientRect();
      const box = container.getBoundingClientRect();
      const delta = clampPanelDelta(
        rect,
        {
          left: Math.max(box.left, 0),
          top: Math.max(box.top + topInset, 0),
          right: Math.min(box.right, window.innerWidth),
          bottom: Math.min(box.bottom, window.innerHeight),
        },
        0,
        0,
      );
      if (delta.x !== 0 || delta.y !== 0) {
        update({
          x: offsetRef.current.x + delta.x,
          y: offsetRef.current.y + delta.y,
        });
      }
    };
    onResize();
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, [topInset, update]);

  const panelStyle: CSSProperties = {
    transform: `translate3d(${offset.x}px, ${offset.y}px, 0)`,
  };

  return {
    panelRef,
    panelStyle,
    handleProps: {
      onPointerDown,
      onPointerMove,
      onPointerUp: endDrag,
      onPointerCancel: endDrag,
    },
  };
}
