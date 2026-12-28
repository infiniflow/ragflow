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

import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';
import { ChevronRight } from 'lucide-react';
import {
  memo,
  useCallback,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react';

interface ChatCollapsibleProps {
  /** Controlled open state. Omit to manage state internally via defaultOpen. */
  open?: boolean;
  defaultOpen?: boolean;
  onToggle?: (nextOpen: boolean) => void;
  trigger: ReactNode;
  children: ReactNode;
  className?: string;
  triggerClassName?: string;
  contentClassName?: string;
  /** Keep chevron hidden when the caller renders its own indicator. */
  hideChevron?: boolean;
  /** Animate from 0fr -> 1fr on initial mount when opened during live streaming. */
  animateOnMount?: boolean;
  testId?: string;
}

/**
 * Smooth GPU-friendly collapsible panel powered by CSS Grid row interpolation
 * (`0fr` -> `1fr`), avoiding jarring DOM mount flashes and fixed `max-height` lag.
 */
export const ChatCollapsible = memo(function ChatCollapsible({
  open: controlledOpen,
  defaultOpen = false,
  onToggle,
  trigger,
  children,
  className,
  triggerClassName,
  contentClassName,
  hideChevron = false,
  animateOnMount = false,
  testId,
}: ChatCollapsibleProps) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(defaultOpen);
  const [entered, setEntered] = useState(
    () => !animateOnMount || typeof requestAnimationFrame === 'undefined',
  );
  const isControlled = controlledOpen !== undefined;
  const expanded = isControlled ? controlledOpen : uncontrolledOpen;
  const visuallyExpanded = expanded && entered;
  const triggerRef = useRef<HTMLButtonElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (entered) return;
    let innerFrameId = 0;
    const outerFrameId = requestAnimationFrame(() => {
      innerFrameId = requestAnimationFrame(() => {
        setEntered(true);
      });
    });
    return () => {
      cancelAnimationFrame(outerFrameId);
      if (innerFrameId) {
        cancelAnimationFrame(innerFrameId);
      }
    };
  }, [entered]);

  // Set DOM `inert` imperatively (React 18 does not forward boolean `inert`
  // cleanly) so keyboard Tab focus cannot enter collapsed panels, and return
  // focus to the trigger if collapsing hides the focused descendant.
  useEffect(() => {
    const el = panelRef.current;
    if (!el) return;
    if (expanded) {
      el.removeAttribute('inert');
    } else {
      if (
        typeof document !== 'undefined' &&
        document.activeElement &&
        el.contains(document.activeElement)
      ) {
        triggerRef.current?.focus();
      }
      el.setAttribute('inert', '');
    }
  }, [expanded]);

  const handleToggle = useCallback(() => {
    const next = !expanded;
    if (!isControlled) {
      setUncontrolledOpen(next);
    }
    onToggle?.(next);
  }, [expanded, isControlled, onToggle]);

  return (
    <div
      className={cn(
        'min-w-0',
        animateOnMount && 'motion-safe:animate-chat-status-in',
        className,
      )}
      data-testid={testId}
    >
      <Button
        ref={triggerRef}
        variant="static"
        size="auto"
        type="button"
        aria-expanded={expanded}
        onClick={handleToggle}
        className={cn(
          'group/disclosure flex max-w-full min-w-0 items-center gap-1.5 rounded-lg py-1 text-left text-xs whitespace-normal text-text-secondary transition-colors duration-150 hover:text-text-primary',
          triggerClassName,
        )}
      >
        {!hideChevron && (
          <ChevronRight
            size={14}
            className={cn(
              'shrink-0 text-text-disabled transition-transform duration-200 ease-chat-smooth group-hover/disclosure:text-text-secondary motion-reduce:transition-none',
              visuallyExpanded && 'rotate-90',
            )}
          />
        )}
        {trigger}
      </Button>

      <div
        ref={panelRef}
        aria-hidden={!expanded}
        className={cn(
          'grid transition-[grid-template-rows,opacity] duration-200 ease-chat-smooth motion-reduce:transition-none',
          visuallyExpanded
            ? 'grid-rows-[1fr] opacity-100'
            : 'pointer-events-none grid-rows-[0fr] opacity-0',
        )}
      >
        <div className="min-h-0 overflow-hidden">
          <div
            className={cn(
              'ml-1.5 min-w-0 border-l border-border-default pl-3.5 pt-1 pb-1.5 text-xs text-text-secondary break-words',
              contentClassName,
            )}
          >
            {children}
          </div>
        </div>
      </div>
    </div>
  );
});
