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

import { MessageType } from '@/constants/chat';
import { MessageVirtualizer } from '@/hooks/use-virtual-messages';
import { IMessage } from '@/interfaces/database/chat';
import {
  RefObject,
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
} from 'react';

const AtBottomThresholdPx = 64;
const ReattachBottomThresholdPx = 20;
const MinTurnScrollDurationMs = 280;
const MaxTurnScrollDurationMs = 440;
const ProgrammaticScrollTolerancePx = 4;
const BottomSettleQuietMs = 350;

interface UseSmartAutoScrollOptions {
  conversationId: string;
  messages: IMessage[];
  isStreaming: boolean;
  containerRef: RefObject<HTMLDivElement>;
  composerRef?: RefObject<HTMLDivElement>;
  trailingSpacerRef?: RefObject<HTMLDivElement>;
  virtualizer?: MessageVirtualizer;
}

function getDistanceFromBottom(container: HTMLDivElement): number {
  return Math.max(
    0,
    container.scrollHeight - container.scrollTop - container.clientHeight,
  );
}

function getContainerVerticalPadding(container: HTMLDivElement): {
  paddingTop: number;
  paddingBottom: number;
} {
  if (typeof window === 'undefined' || !window.getComputedStyle) {
    return { paddingTop: 0, paddingBottom: 0 };
  }
  const style = window.getComputedStyle(container);
  return {
    paddingTop: parseFloat(style.paddingTop) || 0,
    paddingBottom: parseFloat(style.paddingBottom) || 0,
  };
}

function setElementHeightPx(
  element: HTMLDivElement | null | undefined,
  heightPx: number,
) {
  if (!element) return;
  const nextHeight = `${heightPx}px`;
  if (element.style.height !== nextHeight) {
    element.style.height = nextHeight;
  }
}

function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || !window.matchMedia) return false;
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

function easeOutQuart(t: number): number {
  return 1 - Math.pow(1 - t, 4);
}

function findUserMessageIndex(
  messages: IMessage[],
  targetKey: string | null,
): number {
  if (!targetKey) return -1;
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const msg = messages[i];
    if (
      msg.role === MessageType.User &&
      (msg.clientKey === targetKey || msg.id === targetKey)
    ) {
      return i;
    }
  }
  return -1;
}

function findLatestUserMessageKey(messages: IMessage[]): string | null {
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const msg = messages[i];
    if (msg.role === MessageType.User) {
      return msg.clientKey ?? msg.id ?? null;
    }
  }
  return null;
}

function measurePinnedTurn(
  container: HTMLDivElement,
  virtualizer: MessageVirtualizer | undefined,
  userIndex: number,
  pinnedKey: string,
): { userStart: number; totalListHeight: number } | null {
  if (virtualizer && typeof virtualizer.getTotalSize === 'function') {
    const totalListHeight = virtualizer.getTotalSize();
    const item = virtualizer.measurementsCache?.[userIndex];
    if (item) {
      return { userStart: item.start, totalListHeight };
    }
  }

  const listNode = container.firstElementChild as HTMLElement | null;
  if (!listNode) return null;
  const escapedKey =
    typeof CSS !== 'undefined' && typeof CSS.escape === 'function'
      ? CSS.escape(pinnedKey)
      : pinnedKey.replace(/["\\]/g, '\\$&');
  const userNode = container.querySelector(
    `[data-index="${userIndex}"], [data-message-id="${escapedKey}"][data-message-role="user"]`,
  ) as HTMLElement | null;
  if (!userNode) return null;

  const listRect = listNode.getBoundingClientRect();
  const userRect = userNode.getBoundingClientRect();
  const userStart = Math.max(0, userRect.top - listRect.top);
  const totalListHeight =
    listNode.offsetHeight || listRect.height || container.scrollHeight;
  return { userStart, totalListHeight };
}

/**
 * Manages Gemini-style chat scrolling and bottom auto-follow:
 * - On a newly submitted turn (when a trailing spacer is mounted), expands a
 *   dynamic bottom runway so the user's question smoothly glides to the top of
 *   the viewport with an ease-out rAF animation, then shrinks the spacer
 *   pixel-for-pixel as the answer streams so the question stays rock-solid.
 * - Once an answer exceeds one viewport height, lets the reader stay at the top
 *   of the response while surfacing `isAtBottom = false` for the jump button;
 *   clicking jump-to-bottom or scrolling to the bottom re-attaches live follow.
 * - Yields immediately on any manual scroll (wheel, touch, pointer, keyboard).
 */
export function useSmartAutoScroll({
  conversationId,
  messages,
  isStreaming,
  containerRef,
  composerRef,
  trailingSpacerRef,
  virtualizer,
}: UseSmartAutoScrollOptions) {
  const shouldFollowRef = useRef(isStreaming);
  const pendingFollowConversationIdRef = useRef<string | null>(null);
  const needsInitialScrollRef = useRef(messages.length === 0);
  const settleBottomRef = useRef(false);
  const settleTimerRef = useRef<number | null>(null);
  const pinnedTurnKeyRef = useRef<string | null>(null);
  const pendingPinRef = useRef<{
    conversationId: string;
    messageKey: string;
  } | null>(null);
  const needsTurnScrollRef = useRef(false);
  const animFrameRef = useRef<number | null>(null);
  const animatingTopRef = useRef(false);
  const expectedScrollTopRef = useRef(0);
  const spacerHeightRef = useRef(0);

  const conversationIdRef = useRef(conversationId);
  const prevLayoutConversationIdRef = useRef(conversationId);
  const prevMessageCountRef = useRef(messages.length);
  const messagesRef = useRef(messages);
  const virtualizerRef = useRef(virtualizer);
  const suppressReattachRef = useRef(false);
  const externalJumpRef = useRef(false);
  const anchoredToTailRef = useRef(true);
  const isStreamingRef = useRef(isStreaming);
  const isAtBottomRef = useRef(true);
  const lastScrollTopRef = useRef(0);
  const [isAtBottom, setIsAtBottom] = useState(true);

  const cancelTurnScrollAnimation = useCallback(() => {
    if (animFrameRef.current !== null) {
      cancelAnimationFrame(animFrameRef.current);
      animFrameRef.current = null;
    }
    animatingTopRef.current = false;
  }, []);

  const clearBottomSettle = useCallback(() => {
    settleBottomRef.current = false;
    if (settleTimerRef.current !== null) {
      window.clearTimeout(settleTimerRef.current);
      settleTimerRef.current = null;
    }
  }, []);

  const armBottomSettle = useCallback(() => {
    settleBottomRef.current = true;
    if (settleTimerRef.current !== null) {
      window.clearTimeout(settleTimerRef.current);
    }
    settleTimerRef.current = window.setTimeout(() => {
      settleTimerRef.current = null;
      settleBottomRef.current = false;
    }, BottomSettleQuietMs);
  }, []);

  const clearTrailingSpacer = useCallback(() => {
    setElementHeightPx(trailingSpacerRef?.current, 0);
    spacerHeightRef.current = 0;
  }, [trailingSpacerRef]);

  const syncTrailingSpacer = useCallback((): {
    userStart: number;
    spacerHeight: number;
  } | null => {
    const container = containerRef.current;
    const pinnedKey = pinnedTurnKeyRef.current;
    if (!container || !pinnedKey) {
      clearTrailingSpacer();
      return null;
    }

    const userIndex = findUserMessageIndex(messagesRef.current, pinnedKey);
    if (userIndex < 0) {
      pinnedTurnKeyRef.current = null;
      needsTurnScrollRef.current = false;
      clearTrailingSpacer();
      return null;
    }

    const metrics = measurePinnedTurn(
      container,
      virtualizerRef.current,
      userIndex,
      pinnedKey,
    );
    if (!metrics) return null;

    const { paddingTop, paddingBottom } =
      getContainerVerticalPadding(container);
    const availableHeight = Math.max(
      0,
      container.clientHeight - paddingTop - paddingBottom,
    );
    const turnHeight = Math.max(0, metrics.totalListHeight - metrics.userStart);
    // When the user message is already at offset 0 (first message with no
    // prologue), no bottom runway is needed to position it at the top.
    const spacerHeight =
      metrics.userStart <= 0
        ? 0
        : Math.max(0, Math.ceil(availableHeight - turnHeight));

    setElementHeightPx(trailingSpacerRef?.current, spacerHeight);
    spacerHeightRef.current = spacerHeight;

    return { userStart: metrics.userStart, spacerHeight };
  }, [clearTrailingSpacer, containerRef, trailingSpacerRef]);

  const animateToPinnedTurn = useCallback(() => {
    const container = containerRef.current;
    if (!container) return;

    const initial = syncTrailingSpacer();
    if (!initial) return;

    cancelTurnScrollAnimation();

    const startTop = container.scrollTop;
    const initialTarget = initial.userStart;
    const distance = Math.abs(initialTarget - startTop);

    if (distance < 2 || prefersReducedMotion()) {
      container.scrollTop = initialTarget;
      lastScrollTopRef.current = container.scrollTop;
      expectedScrollTopRef.current = container.scrollTop;
      const nearBottom =
        getDistanceFromBottom(container) <= AtBottomThresholdPx;
      if (!nearBottom) {
        anchoredToTailRef.current = false;
      }
      isAtBottomRef.current = nearBottom;
      setIsAtBottom(nearBottom);
      return;
    }

    const duration = Math.min(
      MaxTurnScrollDurationMs,
      Math.max(MinTurnScrollDurationMs, 220 + distance * 0.22),
    );
    const startTime = performance.now();
    animatingTopRef.current = true;
    expectedScrollTopRef.current = startTop;
    isAtBottomRef.current = true;
    setIsAtBottom(true);

    const step = () => {
      if (!animatingTopRef.current) return;
      const currentContainer = containerRef.current;
      if (!currentContainer) {
        cancelTurnScrollAnimation();
        return;
      }

      const live = syncTrailingSpacer();
      if (!live) {
        cancelTurnScrollAnimation();
        return;
      }

      const elapsed = Math.max(0, performance.now() - startTime);
      const progress = Math.min(1, elapsed / duration);
      const eased = easeOutQuart(progress);
      const targetTop = live.userStart;
      const nextTop =
        progress >= 1 ? targetTop : startTop + (targetTop - startTop) * eased;

      currentContainer.scrollTop = nextTop;
      lastScrollTopRef.current = currentContainer.scrollTop;
      expectedScrollTopRef.current = currentContainer.scrollTop;

      if (progress >= 1) {
        animFrameRef.current = null;
        animatingTopRef.current = false;
        const nearBottom =
          getDistanceFromBottom(currentContainer) <= AtBottomThresholdPx;
        if (!nearBottom) {
          anchoredToTailRef.current = false;
        }
        isAtBottomRef.current = nearBottom;
        setIsAtBottom(nearBottom);
        return;
      }

      animFrameRef.current = requestAnimationFrame(step);
    };

    animFrameRef.current = requestAnimationFrame(step);
  }, [cancelTurnScrollAnimation, containerRef, syncTrailingSpacer]);

  const startAutoScroll = useCallback(
    (targetConversationId?: string) => {
      cancelTurnScrollAnimation();
      clearBottomSettle();
      pinnedTurnKeyRef.current = null;
      pendingPinRef.current = null;
      needsTurnScrollRef.current = false;
      needsInitialScrollRef.current = false;
      clearTrailingSpacer();

      shouldFollowRef.current = true;
      // Only record a pending follow target when starting a stream for a
      // different conversation whose route switch has not committed yet.
      pendingFollowConversationIdRef.current =
        targetConversationId &&
        targetConversationId !== conversationIdRef.current
          ? targetConversationId
          : null;
      suppressReattachRef.current = false;
      externalJumpRef.current = false;
      anchoredToTailRef.current = true;
      isAtBottomRef.current = true;
      setIsAtBottom(true);
    },
    [cancelTurnScrollAnimation, clearBottomSettle, clearTrailingSpacer],
  );

  const scrollNewTurnToTop = useCallback(
    (targetConversationId: string | undefined, messageKey: string) => {
      // Without a mounted bottom runway spacer, scrolling the latest question
      // to the top of the viewport is clamped by scrollHeight; fall back to
      // classic bottom auto-follow.
      if (!trailingSpacerRef?.current) {
        startAutoScroll(targetConversationId);
        return;
      }

      cancelTurnScrollAnimation();
      clearBottomSettle();
      shouldFollowRef.current = false;
      pendingFollowConversationIdRef.current = null;
      needsInitialScrollRef.current = false;
      suppressReattachRef.current = false;
      externalJumpRef.current = false;
      anchoredToTailRef.current = true;
      isAtBottomRef.current = true;
      setIsAtBottom(true);

      if (
        targetConversationId &&
        targetConversationId !== conversationIdRef.current
      ) {
        pendingPinRef.current = {
          conversationId: targetConversationId,
          messageKey,
        };
        pinnedTurnKeyRef.current = null;
        needsTurnScrollRef.current = false;
        return;
      }

      pendingPinRef.current = null;
      pinnedTurnKeyRef.current = messageKey;
      needsTurnScrollRef.current = true;
    },
    [
      cancelTurnScrollAnimation,
      clearBottomSettle,
      startAutoScroll,
      trailingSpacerRef,
    ],
  );

  const pauseAutoFollow = useCallback(() => {
    cancelTurnScrollAnimation();
    clearBottomSettle();
    shouldFollowRef.current = false;
    pendingFollowConversationIdRef.current = null;
    needsTurnScrollRef.current = false;
    needsInitialScrollRef.current = false;
    suppressReattachRef.current = true;
    externalJumpRef.current = true;
    anchoredToTailRef.current = false;
  }, [cancelTurnScrollAnimation, clearBottomSettle]);

  const jumpToBottom = useCallback(() => {
    const container = containerRef.current;
    if (!container) return;
    cancelTurnScrollAnimation();
    needsTurnScrollRef.current = false;
    needsInitialScrollRef.current = false;
    shouldFollowRef.current = isStreamingRef.current;
    suppressReattachRef.current = false;
    externalJumpRef.current = false;
    anchoredToTailRef.current = true;
    isAtBottomRef.current = true;
    setIsAtBottom(true);
    if (!isStreamingRef.current) {
      armBottomSettle();
    } else {
      clearBottomSettle();
    }
    // Use instant scroll while streaming so incoming chunks don't interrupt a
    // smooth animation and cause a visible jump.
    container.scrollTo({
      top: container.scrollHeight,
      behavior:
        isStreamingRef.current || prefersReducedMotion() ? 'auto' : 'smooth',
    });
    lastScrollTopRef.current = container.scrollTop;
  }, [
    armBottomSettle,
    cancelTurnScrollAnimation,
    clearBottomSettle,
    containerRef,
  ]);

  useEffect(() => {
    const isConversationSwitch = conversationIdRef.current !== conversationId;
    conversationIdRef.current = conversationId;
    const container = containerRef.current;
    if (!container) return;

    lastScrollTopRef.current = container.scrollTop;

    // Preserve a follow or turn-top pin request started right before a new
    // conversation's route change committed, and discard it on unrelated jumps.
    if (pendingFollowConversationIdRef.current) {
      if (pendingFollowConversationIdRef.current === conversationId) {
        shouldFollowRef.current = true;
      }
      pendingFollowConversationIdRef.current = null;
    }

    if (pendingPinRef.current) {
      if (pendingPinRef.current.conversationId === conversationId) {
        pinnedTurnKeyRef.current = pendingPinRef.current.messageKey;
        needsTurnScrollRef.current = true;
        needsInitialScrollRef.current = false;
      } else {
        pinnedTurnKeyRef.current = null;
        needsTurnScrollRef.current = false;
        clearTrailingSpacer();
      }
      pendingPinRef.current = null;
    }

    if (!pinnedTurnKeyRef.current && !needsTurnScrollRef.current) {
      if (messagesRef.current.length === 0) {
        // First open of a conversation whose history has not hydrated yet:
        // land at the bottom as soon as the first snapshot arrives.
        needsInitialScrollRef.current = true;
        anchoredToTailRef.current = true;
      } else {
        needsInitialScrollRef.current = false;
        if (!isStreamingRef.current && !suppressReattachRef.current) {
          anchoredToTailRef.current = true;
          if (isConversationSwitch) {
            container.scrollTo({
              top: Math.max(0, container.scrollHeight - container.clientHeight),
            });
            lastScrollTopRef.current = container.scrollTop;
            isAtBottomRef.current = true;
            setIsAtBottom(true);
          }
          armBottomSettle();
        }
      }

      // Opening or switching back to a session whose turn is already live
      // must immediately attach follow mode instead of waiting for an
      // idle -> streaming edge.
      if (isStreamingRef.current && !suppressReattachRef.current) {
        shouldFollowRef.current = true;
        anchoredToTailRef.current = true;
        container.scrollTo({ top: container.scrollHeight });
        lastScrollTopRef.current = container.scrollTop;
        isAtBottomRef.current = true;
        setIsAtBottom(true);
      }
    }

    // Start the glide after `useVirtualMessages`'s resetKey effect finishes so
    // an initial scrollToEnd on conversation creation cannot clobber it.
    if (
      needsTurnScrollRef.current &&
      findUserMessageIndex(messagesRef.current, pinnedTurnKeyRef.current) >= 0
    ) {
      needsTurnScrollRef.current = false;
      animateToPinnedTurn();
    }

    const handleWheel = (event: WheelEvent) => {
      // Ignore pure horizontal panning (e.g. wide tables or code blocks).
      if (
        event.deltaX !== 0 &&
        Math.abs(event.deltaX) > Math.abs(event.deltaY)
      ) {
        return;
      }
      cancelTurnScrollAnimation();
      clearBottomSettle();
      needsInitialScrollRef.current = false;
      externalJumpRef.current = false;
      if (event.deltaY <= 0) {
        shouldFollowRef.current = false;
        suppressReattachRef.current = true;
        anchoredToTailRef.current = false;
      } else {
        suppressReattachRef.current = false;
      }
    };

    const stopFollowing = () => {
      cancelTurnScrollAnimation();
      clearBottomSettle();
      needsInitialScrollRef.current = false;
      shouldFollowRef.current = false;
      suppressReattachRef.current = true;
      externalJumpRef.current = false;
      anchoredToTailRef.current = false;
    };

    const handleKeyDown = (event: KeyboardEvent) => {
      const target = event.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === 'INPUT' ||
          target.tagName === 'TEXTAREA' ||
          target.tagName === 'SELECT' ||
          target.isContentEditable)
      ) {
        return;
      }
      if (
        event.key === 'End' ||
        event.key === 'PageDown' ||
        event.key === 'ArrowDown' ||
        event.key === ' '
      ) {
        externalJumpRef.current = false;
      }
    };

    const handleScroll = () => {
      const currentTop = container.scrollTop;

      if (animatingTopRef.current) {
        // Ignore our own rAF scroll writes; cancel immediately if the user
        // dragged the scrollbar thumb or pressed a scroll key mid-glide.
        if (
          Math.abs(currentTop - expectedScrollTopRef.current) >
          ProgrammaticScrollTolerancePx
        ) {
          cancelTurnScrollAnimation();
          clearBottomSettle();
          shouldFollowRef.current = false;
          suppressReattachRef.current = true;
          anchoredToTailRef.current = false;
        } else {
          lastScrollTopRef.current = currentTop;
          return;
        }
      }

      const scrolledUp = currentTop < lastScrollTopRef.current;
      const scrolledDown = currentTop > lastScrollTopRef.current;
      lastScrollTopRef.current = currentTop;

      const distance = getDistanceFromBottom(container);
      const nearBottom = distance <= AtBottomThresholdPx;
      isAtBottomRef.current = nearBottom;
      setIsAtBottom(nearBottom);

      // Keyboard navigation (PageUp/ArrowUp/Home) or scrollbar drags do not
      // emit wheel/pointerdown events on the container, so detach whenever
      // scrollTop moves upward or leaves the bottom zone.
      if (scrolledUp || distance > AtBottomThresholdPx) {
        shouldFollowRef.current = false;
        anchoredToTailRef.current = false;
        if (scrolledUp) {
          clearBottomSettle();
        }
      }
      if (distance > ReattachBottomThresholdPx) {
        if (!externalJumpRef.current) {
          suppressReattachRef.current = false;
        }
        return;
      }
      // Keep timeline-driven programmatic jumps (which may clamp at the bottom
      // when the newest reply is short) from re-attaching live follow.
      if (externalJumpRef.current) {
        return;
      }
      // An explicit downward move (e.g. End / PageDown / scrollbar drag back
      // to the bottom after a tiny upward wheel inside the 20px zone) clears
      // reattach suppression so live streaming resumes following.
      if (scrolledDown) {
        suppressReattachRef.current = false;
      }
      if (!suppressReattachRef.current && !scrolledUp) {
        anchoredToTailRef.current = true;
        // Only re-attach bottom follow once the trailing turn spacer is gone
        // (the response actually exceeded one viewport and the user scrolled to
        // its live tail).
        if (isStreamingRef.current && spacerHeightRef.current === 0) {
          shouldFollowRef.current = true;
        }
      }
    };

    container.addEventListener('wheel', handleWheel, { passive: true });
    container.addEventListener('touchstart', stopFollowing, { passive: true });
    container.addEventListener('pointerdown', stopFollowing);
    container.addEventListener('scroll', handleScroll, { passive: true });
    window.addEventListener('keydown', handleKeyDown, { passive: true });

    return () => {
      cancelTurnScrollAnimation();
      clearBottomSettle();
      shouldFollowRef.current = false;
      suppressReattachRef.current = false;
      externalJumpRef.current = false;
      anchoredToTailRef.current = true;
      pinnedTurnKeyRef.current = null;
      needsTurnScrollRef.current = false;
      clearTrailingSpacer();
      container.removeEventListener('wheel', handleWheel);
      container.removeEventListener('touchstart', stopFollowing);
      container.removeEventListener('pointerdown', stopFollowing);
      container.removeEventListener('scroll', handleScroll);
      window.removeEventListener('keydown', handleKeyDown);
    };
  }, [
    animateToPinnedTurn,
    armBottomSettle,
    cancelTurnScrollAnimation,
    clearBottomSettle,
    clearTrailingSpacer,
    conversationId,
    containerRef,
  ]);

  // Compensate scrollTop when the composer / queue bar grows or shrinks:
  // - When a turn is pinned at the top with active runway, shrink/grow the
  //   trailing spacer so the user message stays rock-solid at the top.
  // - Otherwise, compensate only while anchored near the bottom.
  useEffect(() => {
    const wrapper = composerRef?.current;
    const container = containerRef.current;
    if (!wrapper || !container || typeof ResizeObserver === 'undefined') return;

    let previousHeight = wrapper.clientHeight;
    const observer = new ResizeObserver(() => {
      const delta = wrapper.clientHeight - previousHeight;
      previousHeight = wrapper.clientHeight;
      if (delta === 0) return;

      if (pinnedTurnKeyRef.current && spacerHeightRef.current > 0) {
        syncTrailingSpacer();
        return;
      }

      if (shouldFollowRef.current) {
        // Keep pinned to the real bottom on both growth and shrink; applying a
        // negative delta after the browser already clamped scrollTop would pull
        // the viewport above the bottom and detach auto-follow.
        container.scrollTo({ top: container.scrollHeight });
        lastScrollTopRef.current = container.scrollTop;
        isAtBottomRef.current = true;
        return;
      }

      // Evaluate anchoring against the pre-resize distance and explicit tail
      // anchor state (not the wider 64px button threshold) so a detached reader
      // within 64px of the bottom is never yanked back when the composer resizes.
      const preResizeDistance = Math.max(
        0,
        getDistanceFromBottom(container) - delta,
      );
      if (
        anchoredToTailRef.current &&
        preResizeDistance <= AtBottomThresholdPx
      ) {
        if (delta > 0) {
          container.scrollTop += delta;
        } else {
          container.scrollTop = Math.max(
            0,
            container.scrollHeight - container.clientHeight,
          );
        }
        lastScrollTopRef.current = container.scrollTop;
      }
    });

    observer.observe(wrapper);
    return () => observer.disconnect();
  }, [composerRef, containerRef, syncTrailingSpacer]);

  // Keep the trailing spacer synchronized with virtualizer re-measurements,
  // streaming answer growth, and viewport resizes, and keep `isAtBottom`
  // accurate when content expands without firing scroll.
  useEffect(() => {
    const container = containerRef.current;
    const contentNode = container?.firstElementChild;
    if (!container || !contentNode || typeof ResizeObserver === 'undefined') {
      return;
    }

    let rafId: number | null = null;
    const observer = new ResizeObserver(() => {
      if (pinnedTurnKeyRef.current) {
        syncTrailingSpacer();
      }
      if (rafId !== null) return;
      rafId = requestAnimationFrame(() => {
        rafId = null;
        const currentContainer = containerRef.current;
        if (!currentContainer) return;
        if (pinnedTurnKeyRef.current) {
          syncTrailingSpacer();
        }
        if (animatingTopRef.current) return;
        if (shouldFollowRef.current || settleBottomRef.current) {
          currentContainer.scrollTo({
            top: currentContainer.scrollHeight,
          });
          lastScrollTopRef.current = currentContainer.scrollTop;
          isAtBottomRef.current = true;
          setIsAtBottom(true);
          if (settleBottomRef.current) {
            armBottomSettle();
          }
          return;
        }
        const nearBottom =
          getDistanceFromBottom(currentContainer) <= AtBottomThresholdPx;
        if (!nearBottom) {
          anchoredToTailRef.current = false;
        }
        isAtBottomRef.current = nearBottom;
        setIsAtBottom(nearBottom);
      });
    });

    observer.observe(contentNode);
    observer.observe(container);
    return () => {
      observer.disconnect();
      if (rafId !== null) {
        cancelAnimationFrame(rafId);
      }
    };
  }, [armBottomSettle, conversationId, containerRef, syncTrailingSpacer]);

  useLayoutEffect(() => {
    messagesRef.current = messages;
    virtualizerRef.current = virtualizer;
  });

  useLayoutEffect(() => {
    const wasStreaming = isStreamingRef.current;
    isStreamingRef.current = isStreaming;
    const sameConversation =
      prevLayoutConversationIdRef.current === conversationId;
    const prevCount = sameConversation
      ? prevMessageCountRef.current
      : messages.length;
    prevLayoutConversationIdRef.current = conversationId;
    prevMessageCountRef.current = messages.length;

    const container = containerRef.current;
    if (!container) return;

    // Automatically scroll when a queued message drains into a new stream
    // while the user was still anchored at the tail prior to append.
    if (
      !wasStreaming &&
      isStreaming &&
      anchoredToTailRef.current &&
      isAtBottomRef.current &&
      !needsTurnScrollRef.current &&
      !pendingPinRef.current
    ) {
      const latestUserKey = findLatestUserMessageKey(messages);
      if (
        latestUserKey &&
        latestUserKey !== pinnedTurnKeyRef.current &&
        trailingSpacerRef?.current
      ) {
        pinnedTurnKeyRef.current = latestUserKey;
        needsTurnScrollRef.current = true;
        shouldFollowRef.current = false;
      } else if (!pinnedTurnKeyRef.current) {
        shouldFollowRef.current = true;
      }
    }

    if (pinnedTurnKeyRef.current) {
      syncTrailingSpacer();
    }

    if (
      needsTurnScrollRef.current &&
      findUserMessageIndex(messages, pinnedTurnKeyRef.current) >= 0
    ) {
      needsTurnScrollRef.current = false;
      needsInitialScrollRef.current = false;
      animateToPinnedTurn();
      return;
    }

    if (animatingTopRef.current) {
      return;
    }

    // Position the transcript at the bottom when a conversation's initial
    // history snapshot arrives asynchronously after mount/switch. Own the DOM
    // scroll directly (without TanStack's uncancellable scrollToEnd reconcile)
    // and keep a short cancellable settle pin active while tail items measure.
    if (
      needsInitialScrollRef.current &&
      messages.length > 0 &&
      !pendingPinRef.current &&
      !pinnedTurnKeyRef.current
    ) {
      needsInitialScrollRef.current = false;
      if (!suppressReattachRef.current) {
        container.scrollTo({ top: container.scrollHeight });
        lastScrollTopRef.current = container.scrollTop;
        anchoredToTailRef.current = true;
        isAtBottomRef.current = true;
        setIsAtBottom(true);
        if (isStreaming) {
          shouldFollowRef.current = true;
        } else {
          armBottomSettle();
        }
        return;
      }
    }

    if (shouldFollowRef.current) {
      container.scrollTo({ top: container.scrollHeight });
      lastScrollTopRef.current = container.scrollTop;
      anchoredToTailRef.current = true;
      isAtBottomRef.current = true;

      if (!isStreaming) {
        shouldFollowRef.current = false;
      }
      return;
    }

    // Follow an idle append (e.g. a restored server turn completing via poll)
    // when the reader remained anchored at the tail prior to arrival.
    if (
      sameConversation &&
      !isStreaming &&
      prevCount > 0 &&
      messages.length > prevCount &&
      anchoredToTailRef.current &&
      !pinnedTurnKeyRef.current
    ) {
      container.scrollTo({ top: container.scrollHeight });
      lastScrollTopRef.current = container.scrollTop;
      isAtBottomRef.current = true;
      setIsAtBottom(true);
      armBottomSettle();
      return;
    }

    const nearBottom = getDistanceFromBottom(container) <= AtBottomThresholdPx;
    if (!nearBottom) {
      anchoredToTailRef.current = false;
    }
    isAtBottomRef.current = nearBottom;
    setIsAtBottom(nearBottom);
  }, [
    animateToPinnedTurn,
    armBottomSettle,
    conversationId,
    containerRef,
    isStreaming,
    messages,
    syncTrailingSpacer,
    trailingSpacerRef,
  ]);

  return {
    isAtBottom,
    startAutoScroll,
    scrollNewTurnToTop,
    pauseAutoFollow,
    jumpToBottom,
  };
}
