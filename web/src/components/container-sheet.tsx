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

import { cn } from '@/lib/utils';
import {
  PropsWithChildren,
  ReactNode,
  useCallback,
  useLayoutEffect,
  useRef,
} from 'react';
import { Sheet, SheetContent, SheetTitle } from './ui/sheet';

type ContainerSheetProps = PropsWithChildren<{
  open: boolean;
  onClose: () => void;
  container: HTMLElement;
  title: ReactNode;
  className?: string;
}>;

function preventOutsideDismiss(event: Event) {
  event.preventDefault();
}

export function ContainerSheet({
  open,
  onClose,
  container,
  title,
  className,
  children,
}: ContainerSheetProps) {
  const contentRef = useRef<HTMLDivElement | null>(null);

  const handleOpenChange = useCallback(
    (nextOpen: boolean) => {
      if (!nextOpen) {
        onClose();
      }
    },
    [onClose],
  );

  const alignToContainer = useCallback(() => {
    const content = contentRef.current;
    if (!content) {
      return;
    }

    const containerRect = container.getBoundingClientRect();
    content.style.top = `${containerRect.top}px`;
    content.style.right = '0px';
    content.style.bottom = `${window.innerHeight - containerRect.bottom}px`;
  }, [container]);

  const setContentRef = useCallback(
    (content: HTMLDivElement | null) => {
      contentRef.current = content;
      alignToContainer();
    },
    [alignToContainer],
  );

  useLayoutEffect(() => {
    if (!open) {
      return;
    }

    alignToContainer();
    const resizeObserver = new ResizeObserver(alignToContainer);
    resizeObserver.observe(container);
    window.addEventListener('resize', alignToContainer);
    window.addEventListener('scroll', alignToContainer, true);

    return () => {
      resizeObserver.disconnect();
      window.removeEventListener('resize', alignToContainer);
      window.removeEventListener('scroll', alignToContainer, true);
    };
  }, [alignToContainer, container, open]);

  return (
    <Sheet open={open} onOpenChange={handleOpenChange} modal={false}>
      <SheetContent
        ref={setContentRef}
        aria-describedby={undefined}
        onInteractOutside={preventOutsideDismiss}
        className={cn('flex h-auto flex-col', className)}
      >
        <SheetTitle className="pr-6 text-text-primary">{title}</SheetTitle>
        <div className="min-h-0 flex-1 overflow-y-auto">{children}</div>
      </SheetContent>
    </Sheet>
  );
}
