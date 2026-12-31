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

import { useLatest, useMemoizedFn } from 'ahooks';
import noop from 'lodash/noop';
import { animate, usePresence } from 'motion/react';
import { useEffect, useRef, useState } from 'react';
import type { RefObject } from 'react';

const PanelSlideDuration = 0.3;
const PanelSlideEase: [number, number, number, number] = [0.32, 0.72, 0, 1];

function getCurrentPanelFlexGrow(
  container: HTMLDivElement | null,
  panel: HTMLDivElement | null,
  fallback: number,
) {
  const containerWidth = container?.getBoundingClientRect().width ?? 0;
  if (containerWidth <= 0 || !panel) return fallback;
  return (panel.getBoundingClientRect().width / containerWidth) * 100;
}

type UseReferencePanelSlideParams = {
  defaultSize: number;
  containerRef: RefObject<HTMLDivElement | null>;
};

/**
 * Animates a docked right-hand ResizablePanel's flexGrow from 0 to defaultSize on
 * mount and back to 0 before unmount, pushing the sibling chat pane sideways.
 */
export function useReferencePanelSlide({
  defaultSize,
  containerRef,
}: UseReferencePanelSlideParams) {
  const [isPresent, safeToRemove] = usePresence();
  // null hands width control back to ResizablePanelGroup so dragging works.
  const [overrideFlexGrow, setOverrideFlexGrow] = useState<number | null>(0);
  const targetSizeRef = useLatest(defaultSize);
  const lastFlexGrowRef = useRef(0);
  const measureRef = useRef<HTMLDivElement | null>(null);

  const updateFlexGrow = useMemoizedFn((value: number) => {
    lastFlexGrowRef.current = value;
    setOverrideFlexGrow(value);
  });

  const releaseWidthOverride = useMemoizedFn(() => {
    setOverrideFlexGrow(null);
  });

  useEffect(() => {
    const startFlexGrow = isPresent
      ? lastFlexGrowRef.current
      : getCurrentPanelFlexGrow(
          containerRef.current,
          measureRef.current,
          lastFlexGrowRef.current,
        );

    const controls = animate(
      startFlexGrow,
      isPresent ? (targetSizeRef.current ?? 0) : 0,
      {
        duration: PanelSlideDuration,
        ease: PanelSlideEase,
        onUpdate: updateFlexGrow,
        onComplete: isPresent ? releaseWidthOverride : (safeToRemove ?? noop),
      },
    );
    return () => controls.stop();
  }, [
    isPresent,
    containerRef,
    safeToRemove,
    targetSizeRef,
    updateFlexGrow,
    releaseWidthOverride,
  ]);

  return { measureRef, overrideFlexGrow };
}
