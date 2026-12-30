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
import { useVirtualizer } from '@tanstack/react-virtual';
import {
  type RefObject,
  type ReactNode,
  useCallback,
  useLayoutEffect,
  useRef,
} from 'react';
import { useTranslation } from 'react-i18next';
import type { TimelineTurn } from './chat-timeline-rail';

function HighlightedPreview({
  text,
  match,
}: {
  text: string;
  match?: RegExpExecArray | null;
}) {
  if (!match) return <>{text}</>;
  const matchIdx = match.index;
  const start = Math.max(0, matchIdx - 10);
  const before = (start ? '…' : '') + text.slice(start, matchIdx);

  const after = text.slice(
    matchIdx + match[0].length,
    matchIdx + match[0].length + 160,
  );

  return (
    <>
      {before}
      <mark className="rounded bg-accent-primary/15 px-0.5 text-text-primary">
        {match[0]}
      </mark>
      {after}
    </>
  );
}

function VirtualResults({
  turns,
  selected,
  renderTurn,
}: {
  turns: TimelineTurn[];
  selected: number;
  renderTurn: (turn: TimelineTurn) => ReactNode;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const getItemKey = useCallback((index: number) => turns[index].key, [turns]);
  const list = useVirtualizer({
    count: turns.length,
    getScrollElement: () => ref.current,
    getItemKey,
    estimateSize: () => 30,
    overscan: 5,
  });
  useLayoutEffect(() => {
    list.scrollToIndex(selected, { align: 'auto' });
  }, [list, selected, turns]);
  return (
    <div
      ref={ref}
      className="min-h-0 overflow-y-auto overscroll-contain scrollbar-none"
    >
      <div className="relative" style={{ height: list.getTotalSize() }}>
        {list.getVirtualItems().map((item) => (
          <div
            key={item.key}
            ref={list.measureElement}
            data-index={item.index}
            className="absolute top-0 left-0 w-full flow-root"
            style={{ transform: `translateY(${item.start}px)` }}
          >
            {renderTurn(turns[item.index])}
          </div>
        ))}
      </div>
    </div>
  );
}

// Animate the small preview window from its previous layout. On a fast sweep,
// discard unfinished movement instead of queuing an animation for every turn.
function usePreviewMotion(open: boolean, focus: number) {
  const ref = useRef<HTMLDivElement>(null);
  const previous = useRef(
    new Map<HTMLElement, { top: number; height: number }>(),
  );
  const lastMove = useRef(0);
  useLayoutEffect(() => {
    const list = ref.current;
    if (
      !open ||
      !list ||
      !list.animate ||
      window.matchMedia('(prefers-reduced-motion: reduce)').matches
    ) {
      previous.current.clear();
      return;
    }
    const now = performance.now();
    const rapid = now - lastMove.current < 65;
    lastMove.current = now;
    const offsets = new Map<HTMLElement, { top: number; height: number }>();
    const animations: Animation[] = [];
    for (const row of list.children) {
      if (!(row instanceof HTMLElement)) continue;
      const top = row.offsetTop;
      const height = row.offsetHeight;
      offsets.set(row, { top, height });
      const before = previous.current.get(row);
      if (rapid || !before || (top === before.top && height === before.height))
        continue;
      const reveal = Math.max(0, height - before.height);
      animations.push(
        row.animate(
          [
            {
              transform: `translateY(${before.top - top}px)`,
              clipPath: `inset(0 0 ${reveal}px 0)`,
            },
            { transform: 'translateY(0)', clipPath: 'inset(0)' },
          ],
          { duration: 150, easing: 'cubic-bezier(0.22, 1, 0.36, 1)' },
        ),
      );
    }
    previous.current = offsets;
    return () => animations.forEach((animation) => animation.cancel());
  }, [open, focus]);
  return ref;
}

interface TimelineRowProps {
  turn: TimelineTurn;
  total: number;
  active: number;
  focus: number;
  panelOpen: boolean;
  search?: { pattern?: RegExp; numberMatch?: string; selected: number };
  activeItemRef: RefObject<HTMLButtonElement>;
  jump: (index: number) => () => void;
}

function TurnNumber({
  index,
  search,
}: {
  index: number;
  search: TimelineRowProps['search'];
}) {
  const pattern = search?.pattern;
  if (!pattern && !search?.numberMatch) return null;
  const number = String(index + 1).padStart(2, '0');
  return (
    <span className="text-xs tabular-nums text-text-secondary">
      {search?.numberMatch ? (
        <mark className="rounded bg-accent-primary/15 px-0.5 text-text-primary">
          {number}
        </mark>
      ) : (
        <HighlightedPreview text={number} match={pattern?.exec(number)} />
      )}
    </span>
  );
}

function AnswerPreview({
  turn,
  expanded,
  pattern,
}: {
  turn: TimelineTurn;
  expanded: boolean;
  pattern?: RegExp;
}) {
  if (!expanded && !pattern) return null;
  const body = turn.getAnswer();
  const hit = pattern?.exec(body);
  if (!body || (!expanded && !hit)) return null;
  return (
    <span
      className={cn(
        'mt-1 whitespace-normal break-words text-sm text-text-secondary',
        expanded
          ? 'line-clamp-2 motion-safe:animate-in motion-safe:fade-in'
          : 'block truncate',
      )}
    >
      <HighlightedPreview text={hit ? body : body.slice(0, 240)} match={hit} />
    </span>
  );
}

function TimelineRow({
  turn,
  total,
  active,
  focus,
  panelOpen,
  search,
  activeItemRef,
  jump,
}: TimelineRowProps) {
  const expanded = focus === turn.index;
  const distance = search ? 0 : Math.abs(turn.index - focus);
  return (
    <Button
      type="button"
      variant="static"
      size="auto"
      ref={expanded ? activeItemRef : undefined}
      tabIndex={panelOpen ? 0 : -1}
      onClick={jump(turn.index)}
      data-testid={`chat-timeline-item-${turn.index}`}
      aria-current={active === turn.index}
      className={cn(
        'flex w-full justify-start gap-2 rounded-3xl border-0 px-3 py-1 text-left font-normal leading-5 transition-[color,background-color,opacity] duration-150 hover:bg-text-primary/5 hover:opacity-100 focus-visible:bg-text-primary/5 focus-visible:opacity-100 motion-reduce:transition-none',
        expanded &&
          'my-1 bg-text-primary/[.035] py-2.5 text-[15px] text-text-primary',
        distance === 2 && 'opacity-70',
        distance === 3 && 'opacity-45',
      )}
    >
      <TurnNumber index={turn.index} search={search} />
      <span className="min-w-0 flex-1">
        <span
          className={
            expanded
              ? 'line-clamp-2 whitespace-normal break-words font-medium'
              : 'block truncate'
          }
        >
          <HighlightedPreview
            text={turn.preview}
            match={search?.pattern?.exec(turn.preview)}
          />
        </span>
        {panelOpen && (
          <AnswerPreview
            turn={turn}
            expanded={expanded}
            pattern={search?.pattern}
          />
        )}
      </span>
      {(turn.isLive || turn.hasError) && (
        <span
          className={cn(
            'size-1.5 shrink-0 rounded-full',
            turn.isLive
              ? 'bg-accent-primary motion-safe:animate-pulse'
              : 'bg-state-error',
          )}
        />
      )}
      {expanded && (
        <span className="self-end text-xs tabular-nums text-text-secondary">
          {turn.index + 1}/{total}
        </span>
      )}
    </Button>
  );
}

export function TimelineList({
  turns,
  ...row
}: { turns: TimelineTurn[] } & Omit<TimelineRowProps, 'turn'>) {
  const { focus, search, panelOpen, activeItemRef } = row;
  const { t } = useTranslation();
  const searchOpen = !!search;
  const pattern = search?.pattern;
  const selected = search && turns[search.selected];
  const virtualSearch = searchOpen && turns.length > 40;
  const previewListRef = usePreviewMotion(panelOpen && !searchOpen, focus);
  useLayoutEffect(() => {
    if (searchOpen && !virtualSearch)
      activeItemRef.current?.scrollIntoView?.({ block: 'nearest' });
  }, [searchOpen, virtualSearch, focus, pattern, selected, activeItemRef]);

  const renderTurn = (turn: TimelineTurn) => (
    <TimelineRow key={turn.key} turn={turn} {...row} />
  );

  return (
    <div
      ref={previewListRef}
      className={cn(
        'min-h-0 overflow-y-auto overscroll-contain p-2 scrollbar-none',
        searchOpen && 'max-h-[65vh]',
        virtualSearch && 'flex flex-col overflow-hidden',
      )}
    >
      {searchOpen && (
        <span role="status" className="sr-only">
          {selected &&
            `${search.selected + 1}/${turns.length} · ${selected.preview}`}
        </span>
      )}
      {searchOpen && !turns.length && (
        <p
          className="px-2 py-4 text-sm text-text-secondary"
          data-testid="chat-timeline-empty"
        >
          {t('chat.turn.timelineNoMatch')}
        </p>
      )}

      {virtualSearch ? (
        <VirtualResults
          turns={turns}
          selected={search.selected}
          renderTurn={renderTurn}
        />
      ) : (
        turns.map(renderTurn)
      )}
    </div>
  );
}
