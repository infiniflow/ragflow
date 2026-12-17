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

interface UseSmartAutoScrollOptions {
  conversationId: string;
  messages: IMessage[];
  isStreaming: boolean;
  containerRef: RefObject<HTMLDivElement>;
  composerRef?: RefObject<HTMLDivElement>;
}

function getDistanceFromBottom(container: HTMLDivElement): number {
  return Math.max(
    0,
    container.scrollHeight - container.scrollTop - container.clientHeight,
  );
}

/**
 * Keeps the transcript pinned to its real scrollHeight while a turn is
 * streaming (compensating for ResizeObserver lag in virtualized lists and
 * composer height changes), yields immediately on upward user scroll without
 * snapping back, and reports `isAtBottom` for the jump-to-bottom control.
 */
export function useSmartAutoScroll({
  conversationId,
  messages,
  isStreaming,
  containerRef,
  composerRef,
}: UseSmartAutoScrollOptions) {
  const shouldFollowRef = useRef(false);
  const pendingFollowConversationIdRef = useRef<string | null>(null);
  const suppressReattachRef = useRef(false);
  const isStreamingRef = useRef(isStreaming);
  const isAtBottomRef = useRef(true);
  const [isAtBottom, setIsAtBottom] = useState(true);

  const startAutoScroll = useCallback((targetConversationId?: string) => {
    shouldFollowRef.current = true;
    pendingFollowConversationIdRef.current = targetConversationId ?? null;
    suppressReattachRef.current = false;
    isAtBottomRef.current = true;
    setIsAtBottom(true);
  }, []);

  const pauseAutoFollow = useCallback(() => {
    shouldFollowRef.current = false;
    pendingFollowConversationIdRef.current = null;
    suppressReattachRef.current = true;
  }, []);

  const jumpToBottom = useCallback(() => {
    const container = containerRef.current;
    if (!container) return;
    shouldFollowRef.current = isStreamingRef.current;
    suppressReattachRef.current = false;
    isAtBottomRef.current = true;
    setIsAtBottom(true);
    // Use instant scroll while streaming so incoming chunks don't interrupt a
    // smooth animation and cause a visible jump.
    container.scrollTo({
      top: container.scrollHeight,
      behavior: isStreamingRef.current ? 'auto' : 'smooth',
    });
  }, [containerRef]);

  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;

    // Preserve a follow request started right before a new conversation's
    // route change committed so the first streamed answer stays pinned.
    if (
      pendingFollowConversationIdRef.current &&
      pendingFollowConversationIdRef.current === conversationId
    ) {
      shouldFollowRef.current = true;
      pendingFollowConversationIdRef.current = null;
    }

    const handleWheel = (event: WheelEvent) => {
      // Ignore pure horizontal panning (e.g. wide tables or code blocks).
      if (event.deltaY === 0 && event.deltaX !== 0) {
        return;
      }
      if (event.deltaY <= 0) {
        shouldFollowRef.current = false;
        suppressReattachRef.current = true;
      } else {
        suppressReattachRef.current = false;
      }
    };

    const stopFollowing = () => {
      shouldFollowRef.current = false;
      suppressReattachRef.current = true;
    };

    const handleScroll = () => {
      const distance = getDistanceFromBottom(container);
      const nearBottom = distance <= AtBottomThresholdPx;
      isAtBottomRef.current = nearBottom;
      setIsAtBottom(nearBottom);
      if (distance > ReattachBottomThresholdPx) {
        suppressReattachRef.current = false;
        return;
      }
      if (isStreamingRef.current && !suppressReattachRef.current) {
        shouldFollowRef.current = true;
      }
    };

    container.addEventListener('wheel', handleWheel, { passive: true });
    container.addEventListener('touchstart', stopFollowing, { passive: true });
    container.addEventListener('pointerdown', stopFollowing);
    container.addEventListener('scroll', handleScroll, { passive: true });

    return () => {
      shouldFollowRef.current = false;
      suppressReattachRef.current = false;
      container.removeEventListener('wheel', handleWheel);
      container.removeEventListener('touchstart', stopFollowing);
      container.removeEventListener('pointerdown', stopFollowing);
      container.removeEventListener('scroll', handleScroll);
    };
  }, [conversationId, containerRef]);

  // Compensate scrollTop when the composer / queue bar grows or shrinks,
  // but only while anchored near the bottom so reading history never jumps.
  useEffect(() => {
    const wrapper = composerRef?.current;
    const container = containerRef.current;
    if (!wrapper || !container || typeof ResizeObserver === 'undefined') return;

    let previousHeight = wrapper.clientHeight;
    const observer = new ResizeObserver(() => {
      const delta = wrapper.clientHeight - previousHeight;
      previousHeight = wrapper.clientHeight;
      if (delta === 0) return;
      // Evaluate anchoring against the pre-resize distance because the
      // ResizeObserver fires after layout has already shrunk/grown `container`.
      const preResizeDistance = Math.max(
        0,
        getDistanceFromBottom(container) - delta,
      );
      const anchored =
        shouldFollowRef.current || preResizeDistance <= AtBottomThresholdPx;
      if (anchored) {
        container.scrollTop += delta;
      }
    });

    observer.observe(wrapper);
    return () => observer.disconnect();
  }, [composerRef, containerRef]);

  // Follow async height growth (e.g., virtualizer re-measurement, expanding
  // process blocks, code blocks, images) while streaming and pinned to bottom.
  useEffect(() => {
    if (!isStreaming) return;
    const container = containerRef.current;
    const contentNode = container?.firstElementChild;
    if (!container || !contentNode || typeof ResizeObserver === 'undefined') {
      return;
    }

    let rafId: number | null = null;
    const observer = new ResizeObserver(() => {
      if (!shouldFollowRef.current) return;
      if (rafId !== null) return;
      rafId = requestAnimationFrame(() => {
        rafId = null;
        if (shouldFollowRef.current && containerRef.current) {
          containerRef.current.scrollTo({
            top: containerRef.current.scrollHeight,
          });
        }
      });
    });

    observer.observe(contentNode);
    return () => {
      observer.disconnect();
      if (rafId !== null) {
        cancelAnimationFrame(rafId);
      }
    };
  }, [isStreaming, conversationId, containerRef]);

  useLayoutEffect(() => {
    const wasStreaming = isStreamingRef.current;
    isStreamingRef.current = isStreaming;

    const container = containerRef.current;
    if (!container) return;

    // Automatically follow when a queued message drains into a new stream
    // while the user was already anchored near the bottom prior to append.
    if (
      !wasStreaming &&
      isStreaming &&
      isAtBottomRef.current &&
      !suppressReattachRef.current
    ) {
      shouldFollowRef.current = true;
    }

    if (shouldFollowRef.current) {
      container.scrollTo({ top: container.scrollHeight });
      isAtBottomRef.current = true;

      if (!isStreaming) {
        shouldFollowRef.current = false;
      }
      return;
    }

    const nearBottom = getDistanceFromBottom(container) <= AtBottomThresholdPx;
    isAtBottomRef.current = nearBottom;
    setIsAtBottom(nearBottom);
  }, [messages, isStreaming, containerRef]);

  return {
    isAtBottom,
    startAutoScroll,
    pauseAutoFollow,
    jumpToBottom,
  };
}
