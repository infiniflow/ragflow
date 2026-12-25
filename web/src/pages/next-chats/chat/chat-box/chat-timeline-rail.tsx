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

import { splitReasoningSegments } from '@/components/markdown-content/reasoning-segment';
import { Button } from '@/components/ui/button';
import { MessageType } from '@/constants/chat';
import type { MessageVirtualizer } from '@/hooks/use-virtual-messages';
import type { IMessage } from '@/interfaces/database/chat';
import { cn } from '@/lib/utils';
import {
  useDebounceFn,
  useEventListener,
  useMemoizedFn,
  useRafState,
  useSize,
} from 'ahooks';
import escapeRegExp from 'lodash/escapeRegExp';
import findLastIndex from 'lodash/findLastIndex';
import once from 'lodash/once';
import {
  ArrowDownToLine,
  ArrowUpToLine,
  ChevronDown,
  ChevronUp,
  Search,
  X,
} from 'lucide-react';
import {
  type ChangeEvent,
  type FocusEvent,
  type KeyboardEvent,
  type MouseEvent,
  memo,
  type RefObject,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import { TimelineList } from './chat-timeline-list';

export interface TimelineTurn {
  index: number;
  messageIndex: number;
  getAnswer: () => string;
  /** Stable React key that survives optimistic-to-server ID handoff. */
  key: string;
  preview: string;
  isLive: boolean;
  hasError: boolean;
}

interface ChatTimelineRailProps {
  messages: IMessage[];
  virtualizer?: MessageVirtualizer;
  containerRef: RefObject<HTMLDivElement>;
  isStreaming: boolean;
  onJumpToMessage: (messageIndex: number, messageId: string) => void;
  onJumpToBottom: () => void;
}

function replyAfter(messages: IMessage[], index: number) {
  const reply = messages[index + 1];
  return reply?.role === MessageType.Assistant ? reply : undefined;
}

function failed(reply?: IMessage) {
  return (reply?.phase ?? reply?.status) === 'failed';
}

export function extractTimelineTurns(
  messages: IMessage[],
  isStreaming: boolean,
): TimelineTurn[] {
  const liveIndex = isStreaming
    ? findLastIndex(messages, (message) => message?.role === MessageType.User)
    : -1;
  const turns: TimelineTurn[] = [];
  messages.forEach((message, messageIndex) => {
    if (message?.role !== MessageType.User) return;
    const index = turns.length;
    const reply = replyAfter(messages, messageIndex);
    turns.push({
      index,
      messageIndex,
      key: message.clientKey ?? message.id,
      preview:
        message.content?.replace(/\s+/g, ' ').trim() ||
        message.files?.[0]?.name ||
        '#' + (index + 1),
      isLive: messageIndex === liveIndex,
      hasError: failed(reply),
      getAnswer: once(() =>
        messageIndex === liveIndex ? '' : answerText(reply),
      ),
    });
  });
  return turns;
}

function resolveActiveTurnIndex(
  turns: TimelineTurn[],
  virtualizer: MessageVirtualizer | undefined,
  container: HTMLDivElement | null,
): number {
  if (turns.length === 0) return 0;
  if (
    !container ||
    !virtualizer ||
    typeof virtualizer.getVirtualItems !== 'function'
  ) {
    return turns.length - 1;
  }

  const virtualItems = virtualizer.getVirtualItems();
  if (!virtualItems || virtualItems.length === 0) {
    return turns.length - 1;
  }

  const anchorOffset =
    container.scrollTop + Math.min(140, container.clientHeight * 0.25);

  // Pick the highest message index whose start is above or near the anchor line.
  let anchorMessageIndex = virtualItems[0].index;
  for (const vItem of virtualItems) {
    if (vItem.start <= anchorOffset) {
      anchorMessageIndex = vItem.index;
    } else {
      break;
    }
  }

  let active = 0;
  for (let i = 0; i < turns.length; i++) {
    if (turns[i].messageIndex <= anchorMessageIndex) {
      active = i;
    } else {
      break;
    }
  }
  return active;
}

function areTimelineMessagesEqual(
  prevMessages: IMessage[],
  nextMessages: IMessage[],
  isStreaming: boolean,
): boolean {
  if (prevMessages === nextMessages) return true;
  for (let i = 0; i < Math.max(prevMessages.length, nextMessages.length); i++) {
    const prev = prevMessages[i],
      next = nextMessages[i];
    if (prev?.role !== MessageType.User && next?.role !== MessageType.User)
      continue;
    if (
      prev?.role !== next?.role ||
      prev.id !== next.id ||
      prev.clientKey !== next.clientKey ||
      prev.content !== next.content ||
      prev.files?.[0]?.name !== next.files?.[0]?.name
    )
      return false;
    const before = replyAfter(prevMessages, i),
      after = replyAfter(nextMessages, i);
    if (failed(before) !== failed(after)) return false;
    // Streaming text is not shown or searched until the reply settles.
    if (isStreaming && i + 2 >= nextMessages.length) continue;
    if (
      before?.content !== after?.content ||
      before?.turn_view_version !== after?.turn_view_version
    )
      return false;
  }
  return true;
}

function areTimelinePropsEqual(
  prev: ChatTimelineRailProps,
  next: ChatTimelineRailProps,
): boolean {
  return (
    prev.isStreaming === next.isStreaming &&
    prev.virtualizer === next.virtualizer &&
    prev.containerRef === next.containerRef &&
    prev.onJumpToMessage === next.onJumpToMessage &&
    prev.onJumpToBottom === next.onJumpToBottom &&
    areTimelineMessagesEqual(prev.messages, next.messages, next.isStreaming)
  );
}

const TickHeight = 18;

// Match code first so literal markup inside a code span stays searchable.
const inlineMarkup = new RegExp(
  [
    /`([^`]+)`|\[ID:\d+\]/.source,
    // A new "[" or "](" ends the previous candidate instead of rescanning the line.
    /!?\[([^[\]]*)\]\((?:[^)\]]|\](?!\())*\)/.source,
    // Only pair matching delimiters at word boundaries, leaving e.g. x**2 and line_id_1 intact.
    /(?<![\w*])(?<marker>\*\*|~~|\*|_)(?!\s)((?:(?!\k<marker>).)+)(?<!\s)\k<marker>(?![\w*])/
      .source,
  ].join('|'),
  'gi',
);

function answerText(reply?: IMessage) {
  if (!reply?.content) return '';
  // Match MarkdownContent: structured replies already separate reasoning from the answer.
  const text =
    reply.turn_view_version === 1
      ? reply.content
      : splitReasoningSegments(reply.content)
          .filter((segment) => segment.kind === 'markdown')
          .map((segment) => segment.text)
          .join(' ');
  let fence = '';
  return text
    .split('\n')
    .map((line) => {
      const delimiter = line.match(/^ *(`{3,}|~{3,})/)?.[1];
      if (fence) {
        if (!line.trim().startsWith(fence)) return line;
        fence = '';
        return '';
      }
      if (delimiter) {
        fence = delimiter;
        return '';
      }
      return line
        .replace(/^ *#{1,6} +/, '')
        .replace(/^ *\|? *:?-+:? *(?:\| *:?-+:? *)+\|? *$/, '')
        .replace(/^ *\|(.+)\| *$/, (_, row: string) => row.replaceAll('|', ' '))
        .replace(
          inlineMarkup,
          (_, code, label, _marker, emphasis) =>
            code ?? label ?? emphasis ?? '',
        );
    })
    .join(' ')
    .replace(/\s+/g, ' ')
    .trim();
}

function useActiveTurn(
  turns: TimelineTurn[],
  virtualizer: MessageVirtualizer | undefined,
  containerRef: ChatTimelineRailProps['containerRef'],
) {
  const [active, setActive] = useState(0);
  const update = useMemoizedFn(() =>
    setActive(resolveActiveTurnIndex(turns, virtualizer, containerRef.current)),
  );
  useEffect(() => {
    const container = containerRef.current;
    if (!container || turns.length < 2) return;
    let frame: number | undefined;
    const schedule = () => {
      if (frame !== undefined) return;
      frame = requestAnimationFrame(() => {
        frame = undefined;
        update();
      });
    };
    schedule();
    container.addEventListener('scroll', schedule, { passive: true });
    return () => {
      container.removeEventListener('scroll', schedule);
      if (frame !== undefined) cancelAnimationFrame(frame);
    };
  }, [containerRef, turns.length, update]);
  return { active: Math.min(active, turns.length - 1), setActive };
}

type Navigation =
  | { index: number; firstTick?: number }
  | { query: string; selected: number }
  | null;

function searchTurns(turns: TimelineTurn[], query: string) {
  if (!query) return { matches: turns };
  if (/^#\d+$/.test(query)) {
    const exact = turns[Number(query.slice(1)) - 1];
    return { matches: exact ? [exact] : [], numberMatch: query.slice(1) };
  }
  // Match directly against the source so Unicode case folding never shifts the highlight.
  const pattern = new RegExp(escapeRegExp(query), 'iu');
  const matches = turns.filter(
    (turn) =>
      pattern.test(turn.preview) ||
      pattern.test(String(turn.index + 1).padStart(2, '0')) ||
      pattern.test(turn.getAnswer()),
  );
  return { matches, pattern };
}

function isComposing(event: KeyboardEvent) {
  return event.nativeEvent.isComposing || event.keyCode === 229;
}

function TimelineSearchBar({
  inputRef,
  query,
  count,
  total,
  changeQuery,
  move,
  select,
  clearSearch,
  dismiss,
}: {
  query: string;
  changeQuery: (event: ChangeEvent<HTMLInputElement>) => void;
  move: (step: number) => () => void;
  select: () => void;
  clearSearch: () => void;
  inputRef: RefObject<HTMLInputElement>;
  count: number;
  total: number;
  dismiss: () => void;
}) {
  const { t } = useTranslation();
  const handleInputKey = (event: KeyboardEvent<HTMLInputElement>) => {
    if (isComposing(event)) return;
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      move(event.key === 'ArrowDown' ? 1 : -1)();
    } else if (event.key === 'Enter' && count) {
      event.preventDefault();
      select();
    }
  };
  return (
    <div className="flex shrink-0 items-center gap-1 border-b border-border-default px-3 py-2 text-text-secondary focus-within:border-accent-primary">
      <Search className="size-4 shrink-0" />
      <input
        ref={inputRef}
        type="text"
        value={query}
        onChange={changeQuery}
        onKeyDown={handleInputKey}
        placeholder={t('chat.turn.timelineSearchPlaceholder')}
        aria-label={t('chat.turn.timelineSearchPlaceholder')}
        data-testid="chat-timeline-search"
        className="h-7 min-w-0 flex-1 bg-transparent px-1 text-sm text-text-primary outline-none placeholder:text-text-secondary"
      />
      <span
        className="text-xs tabular-nums"
        aria-live="polite"
        data-testid="chat-timeline-count"
      >
        {query.trim() ? `${count}/${total}` : total}
      </span>
      <Button
        type="button"
        variant="ghost"
        size="icon-xs"
        disabled={!count}
        onClick={move(-1)}
        aria-label={t('common.previous')}
      >
        <ChevronUp />
      </Button>
      <Button
        type="button"
        variant="ghost"
        size="icon-xs"
        disabled={!count}
        onClick={move(1)}
        aria-label={t('common.next')}
      >
        <ChevronDown />
      </Button>
      <Button
        type="button"
        variant="ghost"
        size="icon-xs"
        onClick={query ? clearSearch : dismiss}
        data-testid={query ? 'chat-timeline-search-clear' : undefined}
        aria-label={query ? t('common.clear') : t('common.close')}
      >
        <X />
      </Button>
    </div>
  );
}

function TimelineBoundary({
  top = false,
  count,
  onJump,
}: {
  top?: boolean;
  count: number;
  onJump: () => void;
}) {
  const { t } = useTranslation();
  const label = top ? t('chat.turn.jumpToTop') : t('chat.turn.jumpToBottom');
  const Icon = top ? ArrowUpToLine : ArrowDownToLine;
  return (
    <Button
      type="button"
      variant="ghost"
      size="icon-xs"
      className={cn(
        'absolute text-xs tabular-nums',
        top ? 'bottom-full' : 'top-full',
        !count &&
          'opacity-0 group-hover/rail:opacity-100 focus-visible:opacity-100',
      )}
      aria-label={label}
      title={label}
      onClick={onJump}
    >
      {count || <Icon />}
    </Button>
  );
}

function TimelineTicks({
  turns,
  firstTick,
  endTick,
  active,
  focus,
  preview,
  wheelPreview,
  jump,
  scheduleClose,
}: {
  turns: TimelineTurn[];
  firstTick: number;
  endTick: number;
  active: number;
  focus: number;
  preview: (index: number) => () => void;
  wheelPreview: boolean;
  jump: (index: number) => () => void;
  scheduleClose: () => void;
}) {
  // Fractional positions affect only the ticks, never list selection or transcript scroll.
  const [pointer, setPointer] = useRafState<number | null>(null);
  const cursor =
    pointer !== null && Math.round(pointer) === focus ? pointer : focus;
  const followCursor = (event: MouseEvent<HTMLDivElement>) => {
    const y = event.clientY - event.currentTarget.getBoundingClientRect().top;
    setPointer(firstTick + y / TickHeight - 0.5);
  };
  const leave = () => {
    setPointer(null);
    scheduleClose();
  };
  return (
    <div
      data-testid="chat-timeline-ticks"
      onMouseEnter={preview(active)}
      onMouseMove={followCursor}
      onMouseLeave={leave}
      className="w-full"
    >
      {turns.slice(firstTick, endTick).map((turn, pos) => {
        const index = firstTick + pos;
        const distance = Math.abs(index - cursor);
        const showTurn = preview(index);
        const focusTick = (event: FocusEvent<HTMLButtonElement>) => {
          if (event.currentTarget.matches(':focus-visible')) showTurn();
        };
        // At either end of the window a wheel step can move the preview without moving the tick.
        const select = (event: MouseEvent<HTMLButtonElement>) =>
          jump(wheelPreview && event.detail > 0 ? focus : index)();
        return (
          <Button
            key={turn.key}
            type="button"
            variant="static"
            size="auto"
            className="relative flex w-full border-0 focus-visible:ring-1 focus-visible:ring-accent-primary"
            style={{ height: TickHeight }}
            onFocus={wheelPreview ? focusTick : showTurn}
            onMouseEnter={showTurn}
            onClick={select}
            aria-current={active === index}
            aria-label={`${turn.index + 1}. ${turn.preview}`}
            data-testid={`chat-timeline-tick-${index}`}
          >
            {index === active && focus !== active && (
              <span className="absolute left-0 size-1 rounded-full bg-accent-primary" />
            )}
            <span
              className={cn(
                'h-[3px] w-6 rounded-full bg-text-primary transition-[transform,opacity] duration-100 ease-chat-smooth motion-reduce:transition-none',
                turn.hasError && 'bg-state-error',
                turn.isLive && 'bg-accent-primary motion-safe:animate-pulse',
              )}
              style={{
                transform: `scaleX(${Math.max(0.34, 1 - distance * 0.095)})`,
                opacity: Math.max(0.22, 1 - distance * 0.115),
              }}
            />
          </Button>
        );
      })}
    </div>
  );
}

function useTimelineView(
  turns: TimelineTurn[],
  navigation: Navigation,
  active: number,
  height: number,
) {
  const search = navigation && 'query' in navigation ? navigation : null;
  const preview = navigation && 'index' in navigation ? navigation : null;
  const query = search?.query.trim() ?? '';
  const { matches, pattern, numberMatch } = useMemo(
    () => searchTurns(turns, query),
    [turns, query],
  );
  const selected = Math.min(search?.selected ?? 0, matches.length - 1);
  const focus = search
    ? (matches[selected]?.index ?? active)
    : Math.min(preview?.index ?? active, turns.length - 1);
  // Reserve the expanded row first; surrounding rows can be dropped on short screens.
  const radius = Math.max(0, Math.min(3, Math.floor((height - 128) / 56)));
  const visibleTurns = search
    ? matches
    : turns.slice(Math.max(0, focus - radius), focus + radius + 1);
  // Leave room for the controls and keep the preview on the rail when it shrinks.
  const capacity = Math.max(1, Math.floor((height - 112) / TickHeight));
  const tickCount = Math.min(15, capacity, turns.length);
  const center = search ? focus : active;
  const start = preview?.firstTick ?? center - Math.floor(tickCount / 2);
  const firstTick = Math.max(
    0,
    focus - tickCount + 1,
    Math.min(start, focus, turns.length - tickCount),
  );
  return {
    search: search
      ? { query: search.query, pattern, numberMatch, selected }
      : undefined,
    focus,
    visibleTurns,
    firstTick,
    tickCount,
    endTick: firstTick + tickCount,
    wheelPreview: preview?.firstTick !== undefined,
  };
}

function useTimelineWheel(
  navRef: RefObject<HTMLElement>,
  enabled: boolean,
  onStep: (step: number) => void,
) {
  const wheelDelta = useRef(0);
  useEffect(() => {
    if (!enabled) wheelDelta.current = 0;
  }, [enabled]);
  useEventListener(
    'wheel',
    (event: WheelEvent) => {
      if (
        event.ctrlKey ||
        event.metaKey ||
        !event.deltaY ||
        Math.abs(event.deltaX) > Math.abs(event.deltaY)
      )
        return;
      event.preventDefault();
      const step = Math.sign(event.deltaY);
      if (Math.sign(wheelDelta.current) !== step) wheelDelta.current = 0;
      wheelDelta.current += event.deltaY;
      if (event.deltaMode === 0 && Math.abs(wheelDelta.current) < 36) return;
      wheelDelta.current = 0;
      onStep(step);
    },
    { target: navRef, passive: false, enable: enabled },
  );
}

function useTimelinePanel(onClose: () => void) {
  const navRef = useRef<HTMLElement>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const { run: scheduleClose, cancel: cancelClose } = useDebounceFn(
    () => {
      const focused = document.activeElement;
      if (
        panelRef.current?.contains(focused) ||
        (focused !== triggerRef.current &&
          navRef.current?.contains(focused) &&
          focused?.matches(':focus-visible'))
      )
        return;
      onClose();
    },
    { wait: 150 },
  );
  const closePanel = () => {
    cancelClose();
    onClose();
  };
  const dismiss = () => {
    closePanel();
    triggerRef.current?.focus();
  };
  return {
    navRef,
    panelRef,
    triggerRef,
    cancelClose,
    scheduleClose,
    closePanel,
    dismiss,
  };
}

export const ChatTimelineRail = memo(function ChatTimelineRail({
  messages,
  virtualizer,
  containerRef,
  isStreaming,
  onJumpToMessage,
  onJumpToBottom,
}: ChatTimelineRailProps) {
  const { t } = useTranslation();
  const turns = useMemo(
    () => extractTimelineTurns(messages, isStreaming),
    [messages, isStreaming],
  );
  const hasTimeline = turns.length >= 2;
  const { active, setActive } = useActiveTurn(turns, virtualizer, containerRef);
  const [navigation, setNavigation] = useState<Navigation>(null);
  const panelOpen = !!navigation;
  const searchInputRef = useRef<HTMLInputElement>(null);
  const {
    navRef,
    panelRef,
    triggerRef,
    cancelClose,
    scheduleClose,
    closePanel,
    dismiss,
  } = useTimelinePanel(() => setNavigation(null));
  const activeItemRef = useRef<HTMLButtonElement>(null);
  const size = useSize(() => navRef.current ?? containerRef.current);
  const height = size?.height || 600;
  const {
    search,
    focus,
    visibleTurns,
    firstTick,
    endTick,
    tickCount,
    wheelPreview,
  } = useTimelineView(turns, navigation, active, height);
  const searchOpen = !!search;
  useLayoutEffect(() => {
    if (searchOpen) searchInputRef.current?.focus();
  }, [searchOpen]);
  const openSearch = () => setNavigation({ query: '', selected: active });
  const clearSearch = () => {
    openSearch();
    searchInputRef.current?.focus();
  };
  const changeQuery = (event: ChangeEvent<HTMLInputElement>) => {
    const value = event.target.value;
    setNavigation({ query: value, selected: value.trim() ? 0 : active });
  };
  const move = (step: number) => () => {
    if (!search || !visibleTurns.length) return;
    searchInputRef.current?.focus();
    setNavigation({
      query: search.query,
      selected:
        (search.selected + step + visibleTurns.length) % visibleTurns.length,
    });
  };

  useTimelineWheel(navRef, panelOpen && !searchOpen, (step) => {
    // Keep the preview aligned with the pointer while shifting the history window.
    const next = Math.max(0, Math.min(turns.length - 1, focus + step));
    if (next === focus) return;
    setNavigation({
      index: next,
      firstTick: Math.max(
        0,
        Math.min(turns.length - tickCount, firstTick + step),
      ),
    });
  });
  const tickOffset = (focus - firstTick - (tickCount - 1) / 2) * TickHeight;
  useLayoutEffect(() => {
    const panel = panelRef.current;
    const item = activeItemRef.current;
    if (!panel || !item || !panelOpen || searchOpen) return;
    // Align the expanded question with its tick, even for multi-line answers.
    const top =
      height / 2 + tickOffset - item.offsetTop - item.offsetHeight / 2;
    panel.style.top =
      Math.max(0, Math.min(top, height - panel.offsetHeight)) + 'px';
  }, [panelRef, panelOpen, searchOpen, tickOffset, focus, size, height, turns]);

  const showPreview = (index: number) => () => {
    cancelClose();
    if (!search)
      setNavigation({ index, firstTick: wheelPreview ? firstTick : undefined });
  };
  const jump = (index: number) => () => {
    const turn = turns[index];
    if (!turn) return;
    if (panelRef.current?.contains(document.activeElement))
      triggerRef.current?.focus();
    closePanel();
    setActive(index);
    onJumpToMessage(turn.messageIndex, turn.key);
  };
  const jumpLatest = () => {
    closePanel();
    setActive(turns.length - 1);
    onJumpToBottom();
  };
  const handleKeyDown = (event: KeyboardEvent<HTMLElement>) => {
    if (isComposing(event)) return;
    if (event.key === 'Escape' && panelOpen) {
      event.stopPropagation();
      if (search?.query) clearSearch();
      else dismiss();
      return;
    }
    if (event.target === searchInputRef.current) return;
    if (event.key === 'Home' || event.key === 'End') {
      event.preventDefault();
      if (event.key === 'Home') jump(0)();
      else jumpLatest();
    }
  };
  if (!hasTimeline) return null;

  return (
    <nav
      ref={navRef}
      aria-label={t('chat.turn.timeline')}
      data-testid="chat-timeline-rail"
      onKeyDown={handleKeyDown}
      onFocus={cancelClose}
      onBlur={scheduleClose}
      className="pointer-events-none absolute inset-0 z-20 hidden items-center justify-end pr-2 xl:flex"
    >
      <div className="group/rail pointer-events-auto relative flex w-8 flex-col items-center">
        <Button
          ref={triggerRef}
          type="button"
          variant="ghost"
          size="icon-sm"
          className="absolute bottom-full mb-6 rounded-full"
          data-testid="chat-timeline-open-search"
          aria-label={t('chat.turn.timelineSearchPlaceholder')}
          aria-expanded={searchOpen}
          onClick={search ? dismiss : openSearch}
        >
          <Search />
        </Button>
        <TimelineBoundary top count={firstTick} onJump={jump(0)} />
        <TimelineTicks
          turns={turns}
          firstTick={firstTick}
          endTick={endTick}
          active={active}
          focus={focus}
          preview={showPreview}
          wheelPreview={wheelPreview}
          jump={jump}
          scheduleClose={scheduleClose}
        />
        <TimelineBoundary count={turns.length - endTick} onJump={jumpLatest} />
      </div>

      <div
        ref={panelRef}
        data-testid="chat-timeline-panel"
        aria-hidden={!panelOpen}
        onMouseEnter={panelOpen ? cancelClose : undefined}
        onMouseLeave={searchOpen ? undefined : scheduleClose}
        className={cn(
          'absolute right-10 flex max-h-full w-[min(28rem,calc(100%-3rem))] flex-col pr-2 transition-[opacity,transform,top] duration-150 ease-chat-smooth motion-reduce:transition-none',
          panelOpen
            ? 'pointer-events-auto translate-x-0 opacity-100'
            : 'pointer-events-none translate-x-1.5 opacity-0',
        )}
        style={
          searchOpen ? { top: 'max(0px, 50% - 32.5vh - 1.5rem)' } : undefined
        }
      >
        <div className="flex min-h-0 flex-col overflow-hidden rounded-4xl bg-bg-base shadow-xl ring-1 ring-text-primary/5">
          {search && (
            <TimelineSearchBar
              inputRef={searchInputRef}
              query={search.query}
              count={visibleTurns.length}
              total={turns.length}
              changeQuery={changeQuery}
              move={move}
              select={jump(focus)}
              clearSearch={clearSearch}
              dismiss={dismiss}
            />
          )}
          <TimelineList
            turns={visibleTurns}
            total={turns.length}
            active={active}
            focus={focus}
            panelOpen={panelOpen}
            search={search}
            activeItemRef={activeItemRef}
            jump={jump}
          />
        </div>
      </div>
    </nav>
  );
}, areTimelinePropsEqual);
