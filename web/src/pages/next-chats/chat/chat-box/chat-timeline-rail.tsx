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
import { MessageType } from '@/constants/chat';
import type { MessageVirtualizer } from '@/hooks/use-virtual-messages';
import type { IMessage } from '@/interfaces/database/chat';
import { cn } from '@/lib/utils';
import { ArrowDownToLine, ArrowUpToLine, Search, X } from 'lucide-react';
import {
  type ChangeEvent,
  type KeyboardEvent,
  memo,
  type RefObject,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';

export interface TimelineTurn {
  turnNumber: number;
  messageIndex: number;
  id: string;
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

export function extractTimelineTurns(
  messages: IMessage[],
  isStreaming: boolean,
): TimelineTurn[] {
  const userIndices: number[] = [];
  for (let i = 0; i < messages.length; i++) {
    if (messages[i]?.role === MessageType.User) {
      userIndices.push(i);
    }
  }

  return userIndices.map((messageIndex, idx) => {
    const message = messages[messageIndex];
    const nextMessage = messages[messageIndex + 1];
    const normalized = (message.content ?? '').replace(/\s+/g, ' ').trim();
    const fallbackFile = message.files?.[0]?.name ?? '';
    const isLastTurn = idx === userIndices.length - 1;
    const replyPhase =
      nextMessage?.role === MessageType.Assistant
        ? (nextMessage.phase ?? nextMessage.status)
        : undefined;

    return {
      turnNumber: idx + 1,
      messageIndex,
      id: message.id,
      key: message.clientKey ?? message.id,
      preview: normalized || fallbackFile || `#${idx + 1}`,
      isLive: isStreaming && isLastTurn,
      hasError: replyPhase === 'failed',
    };
  });
}

function HighlightedPreview({ text, query }: { text: string; query: string }) {
  if (!query) return <>{text}</>;
  const lowerText = text.toLowerCase();
  const lowerQuery = query.toLowerCase();
  const matchIdx = lowerText.indexOf(lowerQuery);
  if (matchIdx === -1) return <>{text}</>;

  const before = text.slice(0, matchIdx);
  const match = text.slice(matchIdx, matchIdx + query.length);
  const after = text.slice(matchIdx + query.length);

  return (
    <>
      {before}
      <mark className="rounded bg-accent-primary/15 px-0.5 text-text-primary">
        {match}
      </mark>
      {after}
    </>
  );
}

function HighlightedTurnNumber({
  turnNumber,
  query,
}: {
  turnNumber: number;
  query: string;
}) {
  const label = String(turnNumber).padStart(2, '0');
  if (!query) return <>{label}</>;

  const normalizedQuery = query.startsWith('#') ? query.slice(1) : query;
  const matchIdx = label.indexOf(normalizedQuery);
  if (matchIdx === -1) return <>{label}</>;

  return (
    <>
      {label.slice(0, matchIdx)}
      <mark className="rounded bg-accent-primary/15 px-0.5 text-text-primary">
        {label.slice(matchIdx, matchIdx + normalizedQuery.length)}
      </mark>
      {label.slice(matchIdx + normalizedQuery.length)}
    </>
  );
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
): boolean {
  if (prevMessages === nextMessages) return true;
  let pi = 0;
  let ni = 0;

  while (true) {
    while (
      pi < prevMessages.length &&
      prevMessages[pi]?.role !== MessageType.User
    ) {
      pi++;
    }
    while (
      ni < nextMessages.length &&
      nextMessages[ni]?.role !== MessageType.User
    ) {
      ni++;
    }

    const pDone = pi >= prevMessages.length;
    const nDone = ni >= nextMessages.length;
    if (pDone || nDone) {
      return pDone && nDone;
    }

    if (pi !== ni) return false;
    const pMsg = prevMessages[pi];
    const nMsg = nextMessages[ni];
    if (
      pMsg.id !== nMsg.id ||
      pMsg.clientKey !== nMsg.clientKey ||
      pMsg.content !== nMsg.content ||
      pMsg.files?.[0]?.name !== nMsg.files?.[0]?.name
    ) {
      return false;
    }

    const pNext = prevMessages[pi + 1];
    const nNext = nextMessages[ni + 1];
    const pFailed =
      pNext?.role === MessageType.Assistant &&
      (pNext.phase ?? pNext.status) === 'failed';
    const nFailed =
      nNext?.role === MessageType.Assistant &&
      (nNext.phase ?? nNext.status) === 'failed';
    if (pFailed !== nFailed) return false;

    pi++;
    ni++;
  }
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
    areTimelineMessagesEqual(prev.messages, next.messages)
  );
}

/**
 * Right-edge question timeline rail aligned with Orca / Qoder Desktop:
 * - Collapsed by default into sleek minimal tick marks (one per user turn).
 * - Smoothly reveals an interactive floating outline card with instant search
 *   when hovering or focusing the tick rail.
 * - Skips re-renders on assistant streaming text flushes via custom memo
 *   comparison so 60ms chunk updates never recompute turns or re-render ticks.
 */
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
  const [activeTurnIdx, setActiveTurnIdx] = useState(0);
  const [hoverOpen, setHoverOpen] = useState(false);
  const [searchFocused, setSearchFocused] = useState(false);
  const [searchQuery, setSearchQuery] = useState('');
  const navRef = useRef<HTMLElement>(null);
  const closeTimerRef = useRef<number | null>(null);
  const activeItemRef = useRef<HTMLButtonElement>(null);
  const searchInputRef = useRef<HTMLInputElement>(null);

  const panelOpen = hoverOpen || searchFocused;
  const trimmedQuery = searchQuery.trim();

  const filteredTurns = useMemo(() => {
    if (!trimmedQuery) {
      return turns.map((turn, originalIdx) => ({ turn, originalIdx }));
    }
    const lower = trimmedQuery.toLowerCase();
    return turns
      .map((turn, originalIdx) => ({ turn, originalIdx }))
      .filter(({ turn }) => {
        const numLabel = String(turn.turnNumber).padStart(2, '0');
        return (
          turn.preview.toLowerCase().includes(lower) ||
          numLabel.includes(lower) ||
          `#${turn.turnNumber}`.includes(lower)
        );
      });
  }, [trimmedQuery, turns]);

  const openPanel = useCallback(() => {
    if (closeTimerRef.current !== null) {
      window.clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
    setHoverOpen(true);
  }, []);

  const scheduleClosePanel = useCallback(() => {
    if (closeTimerRef.current !== null) {
      window.clearTimeout(closeTimerRef.current);
    }
    closeTimerRef.current = window.setTimeout(() => {
      closeTimerRef.current = null;
      if (
        typeof document !== 'undefined' &&
        document.activeElement &&
        navRef.current?.contains(document.activeElement)
      ) {
        return;
      }
      setHoverOpen(false);
    }, 140);
  }, []);

  useEffect(() => {
    return () => {
      if (closeTimerRef.current !== null) {
        window.clearTimeout(closeTimerRef.current);
      }
    };
  }, []);

  const turnsRef = useRef(turns);
  const virtualizerRef = useRef(virtualizer);
  const hasTimeline = turns.length >= 2;

  useEffect(() => {
    turnsRef.current = turns;
    virtualizerRef.current = virtualizer;
  }, [turns, virtualizer]);

  useEffect(() => {
    if (!hasTimeline) return;
    const container = containerRef.current;
    if (!container) return;

    let rafId: number | null = null;
    const updateActive = () => {
      rafId = null;
      setActiveTurnIdx(
        resolveActiveTurnIndex(
          turnsRef.current,
          virtualizerRef.current,
          container,
        ),
      );
    };

    const handleScroll = () => {
      if (rafId === null) {
        rafId = requestAnimationFrame(updateActive);
      }
    };

    rafId = requestAnimationFrame(updateActive);
    container.addEventListener('scroll', handleScroll, { passive: true });
    return () => {
      container.removeEventListener('scroll', handleScroll);
      if (rafId !== null) {
        cancelAnimationFrame(rafId);
      }
    };
  }, [hasTimeline, containerRef]);

  useEffect(() => {
    if (!hasTimeline) return;
    const container = containerRef.current;
    if (!container) return;
    const rafId = requestAnimationFrame(() => {
      setActiveTurnIdx(
        resolveActiveTurnIndex(
          turnsRef.current,
          virtualizerRef.current,
          container,
        ),
      );
    });
    return () => cancelAnimationFrame(rafId);
  }, [hasTimeline, turns.length, containerRef]);

  useEffect(() => {
    if (
      panelOpen &&
      !trimmedQuery &&
      typeof activeItemRef.current?.scrollIntoView === 'function'
    ) {
      activeItemRef.current.scrollIntoView({ block: 'nearest' });
    }
  }, [panelOpen, activeTurnIdx, trimmedQuery]);

  const handleSelectTurn = useCallback(
    (turn: TimelineTurn, turnIdx: number) => () => {
      setActiveTurnIdx(turnIdx);
      onJumpToMessage(turn.messageIndex, turn.key);
    },
    [onJumpToMessage],
  );

  const handleJumpTop = useCallback(() => {
    const first = turns[0];
    if (!first) return;
    setActiveTurnIdx(0);
    onJumpToMessage(first.messageIndex, first.key);
  }, [onJumpToMessage, turns]);

  const handleJumpLatest = useCallback(() => {
    setActiveTurnIdx(Math.max(0, turns.length - 1));
    onJumpToBottom();
  }, [onJumpToBottom, turns.length]);

  const handleSearchChange = useCallback(
    (event: ChangeEvent<HTMLInputElement>) => {
      setSearchQuery(event.target.value);
    },
    [],
  );

  const handleClearSearch = useCallback(() => {
    setSearchQuery('');
    searchInputRef.current?.focus();
  }, []);

  const handleSearchFocus = useCallback(() => {
    if (closeTimerRef.current !== null) {
      window.clearTimeout(closeTimerRef.current);
      closeTimerRef.current = null;
    }
    setSearchFocused(true);
  }, []);

  const handleSearchBlur = useCallback(() => {
    setSearchFocused(false);
  }, []);

  const handleSearchKeyDown = useCallback(
    (event: KeyboardEvent<HTMLInputElement>) => {
      if (event.nativeEvent.isComposing || event.keyCode === 229) {
        return;
      }
      if (event.key === 'Escape') {
        event.stopPropagation();
        if (searchQuery) {
          setSearchQuery('');
        } else {
          setSearchFocused(false);
          setHoverOpen(false);
          searchInputRef.current?.blur();
        }
        return;
      }
      if (event.key === 'Enter' && filteredTurns.length > 0) {
        event.preventDefault();
        const first = filteredTurns[0];
        setActiveTurnIdx(first.originalIdx);
        onJumpToMessage(first.turn.messageIndex, first.turn.key);
      }
    },
    [filteredTurns, onJumpToMessage, searchQuery],
  );

  if (turns.length < 2) {
    return null;
  }

  const countLabel = trimmedQuery
    ? `${filteredTurns.length}/${turns.length}`
    : String(turns.length);

  return (
    <nav
      ref={navRef}
      aria-label={t('chat.turn.timeline')}
      data-testid="chat-timeline-rail"
      className="pointer-events-none absolute top-1/2 right-3 z-20 hidden -translate-y-1/2 items-center xl:flex"
    >
      {/* Minimal right-edge tick rail — rendered before the popover in DOM
          order so focusing a tick opens the panel and pressing Tab flows
          naturally into the panel's search and turn controls. */}
      <div
        data-testid="chat-timeline-ticks"
        onMouseEnter={openPanel}
        onMouseLeave={scheduleClosePanel}
        onFocus={openPanel}
        onBlur={scheduleClosePanel}
        className="pointer-events-auto flex max-h-[60vh] flex-col items-end gap-1.5 overflow-y-auto rounded-full py-2 pl-2 pr-0.5 scrollbar-none"
      >
        {turns.map((turn, idx) => {
          const isActive = idx === activeTurnIdx;
          return (
            <button
              key={turn.key}
              type="button"
              onClick={handleSelectTurn(turn, idx)}
              aria-label={`${turn.turnNumber}. ${turn.preview}`}
              title={turn.preview}
              data-testid={`chat-timeline-tick-${idx}`}
              className="group/tick flex h-2.5 items-center justify-end py-1"
            >
              <span
                className={cn(
                  'block h-[3px] rounded-full transition-all duration-200 ease-chat-smooth motion-reduce:transition-none',
                  isActive
                    ? 'w-5 bg-accent-primary'
                    : turn.hasError
                      ? 'w-2.5 bg-state-error/70 group-hover/tick:w-4 group-hover/tick:bg-state-error'
                      : 'w-2.5 bg-border-button group-hover/tick:w-4 group-hover/tick:bg-text-secondary',
                  turn.isLive && 'bg-accent-primary motion-safe:animate-pulse',
                )}
              />
            </button>
          );
        })}
      </div>

      {/* Floating expanded outline popover — positioned outside the tick rail's
          flow box and strictly non-interactive until the tick rail opens it, so
          hovering over chat content to the left of the ticks never triggers it. */}
      <div
        data-testid="chat-timeline-panel"
        aria-hidden={!panelOpen}
        onMouseEnter={panelOpen ? openPanel : undefined}
        onMouseLeave={panelOpen ? scheduleClosePanel : undefined}
        onFocus={openPanel}
        onBlur={scheduleClosePanel}
        className={cn(
          'absolute top-1/2 right-full -translate-y-1/2 pr-2 transition-all duration-200 ease-chat-smooth motion-reduce:transition-none',
          panelOpen
            ? 'pointer-events-auto translate-x-0 scale-100 opacity-100'
            : 'pointer-events-none translate-x-2 scale-95 opacity-0',
        )}
      >
        <div className="w-64 origin-right rounded-2xl border border-border-default bg-bg-base p-2 shadow-xl backdrop-blur-md">
          <div className="mb-1.5 flex items-center justify-between px-2 pt-0.5">
            <div className="flex items-center gap-1.5 text-xs font-medium text-text-secondary">
              <span>{t('chat.turn.timeline')}</span>
              <span
                data-testid="chat-timeline-count"
                className="rounded-full bg-bg-component px-1.5 py-0.5 text-[10px] tabular-nums text-text-disabled"
              >
                {countLabel}
              </span>
            </div>
            <div className="flex items-center gap-0.5">
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                tabIndex={panelOpen ? 0 : -1}
                aria-label={t('chat.turn.jumpToTop')}
                title={t('chat.turn.jumpToTop')}
                onClick={handleJumpTop}
                className="size-6 text-text-secondary hover:text-text-primary"
              >
                <ArrowUpToLine className="size-3.5" />
              </Button>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                tabIndex={panelOpen ? 0 : -1}
                aria-label={t('chat.turn.jumpToBottom')}
                title={t('chat.turn.jumpToBottom')}
                onClick={handleJumpLatest}
                className="size-6 text-text-secondary hover:text-text-primary"
              >
                <ArrowDownToLine className="size-3.5" />
              </Button>
            </div>
          </div>

          <div className="relative mb-1.5 px-1">
            <Search
              size={12}
              className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-text-disabled"
              aria-hidden="true"
            />
            <input
              ref={searchInputRef}
              type="text"
              value={searchQuery}
              tabIndex={panelOpen ? 0 : -1}
              onChange={handleSearchChange}
              onFocus={handleSearchFocus}
              onBlur={handleSearchBlur}
              onKeyDown={handleSearchKeyDown}
              placeholder={t('chat.turn.timelineSearchPlaceholder')}
              aria-label={t('chat.turn.timelineSearchPlaceholder')}
              data-testid="chat-timeline-search"
              className="h-7 w-full rounded-lg border border-border-default bg-bg-input pl-7 pr-6 text-xs text-text-primary placeholder:text-text-disabled focus:border-accent-primary focus:outline-none"
            />
            {searchQuery && (
              <button
                type="button"
                tabIndex={panelOpen ? 0 : -1}
                onClick={handleClearSearch}
                aria-label={t('common.clear', { defaultValue: 'Clear' })}
                data-testid="chat-timeline-search-clear"
                className="absolute top-1/2 right-2.5 flex size-4 -translate-y-1/2 items-center justify-center rounded-full text-text-disabled transition-colors hover:bg-bg-component hover:text-text-primary"
              >
                <X className="size-3" />
              </button>
            )}
          </div>

          {filteredTurns.length === 0 ? (
            <p
              data-testid="chat-timeline-empty"
              className="px-2 py-4 text-center text-xs text-text-disabled"
            >
              {t('chat.turn.timelineNoMatch')}
            </p>
          ) : (
            <ul className="max-h-[48vh] space-y-0.5 overflow-y-auto pr-0.5 scrollbar-auto">
              {filteredTurns.map(({ turn, originalIdx }) => {
                const isActive = originalIdx === activeTurnIdx;
                return (
                  <li key={turn.key}>
                    <button
                      ref={isActive ? activeItemRef : undefined}
                      type="button"
                      tabIndex={panelOpen ? 0 : -1}
                      title={turn.preview}
                      onClick={handleSelectTurn(turn, originalIdx)}
                      data-testid={`chat-timeline-item-${originalIdx}`}
                      className={cn(
                        'group/tl relative flex w-full items-start gap-2 rounded-xl px-2 py-1.5 text-left text-xs transition-colors duration-150',
                        isActive
                          ? 'bg-accent-primary-5 text-text-primary'
                          : 'text-text-secondary hover:bg-bg-component hover:text-text-primary',
                      )}
                    >
                      <span
                        className={cn(
                          'mt-0.5 w-5 shrink-0 font-mono text-[10px] tabular-nums',
                          isActive
                            ? 'font-semibold text-accent-primary'
                            : 'text-text-disabled',
                        )}
                      >
                        <HighlightedTurnNumber
                          turnNumber={turn.turnNumber}
                          query={trimmedQuery}
                        />
                      </span>
                      <span className="line-clamp-2 min-w-0 flex-1 break-words leading-snug">
                        <HighlightedPreview
                          text={turn.preview}
                          query={trimmedQuery}
                        />
                      </span>
                      {turn.isLive && (
                        <span
                          className="mt-1.5 size-1.5 shrink-0 rounded-full bg-accent-primary motion-safe:animate-pulse"
                          aria-hidden="true"
                        />
                      )}
                      {!turn.isLive && turn.hasError && (
                        <span
                          className="mt-1.5 size-1.5 shrink-0 rounded-full bg-state-error"
                          aria-hidden="true"
                        />
                      )}
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      </div>
    </nav>
  );
}, areTimelinePropsEqual);
