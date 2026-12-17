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
}

function getDistanceFromBottom(container: HTMLDivElement): number {
  return Math.max(
    0,
    container.scrollHeight - container.scrollTop - container.clientHeight,
  );
}

/**
 * Keeps the transcript pinned to its real scrollHeight while a turn is
 * streaming (compensating for ResizeObserver lag in virtualized lists),
 * yields immediately when the user scrolls up, and reports `isAtBottom`
 * to drive the floating jump-to-bottom control.
 */
export function useSmartAutoScroll({
  conversationId,
  messages,
  isStreaming,
  containerRef,
}: UseSmartAutoScrollOptions) {
  const shouldFollowRef = useRef(false);
  const isStreamingRef = useRef(isStreaming);
  const [isAtBottom, setIsAtBottom] = useState(true);

  useEffect(() => {
    isStreamingRef.current = isStreaming;
  }, [isStreaming]);

  const startAutoScroll = useCallback(() => {
    shouldFollowRef.current = true;
    setIsAtBottom(true);
  }, []);

  const pauseAutoFollow = useCallback(() => {
    shouldFollowRef.current = false;
  }, []);

  const jumpToBottom = useCallback(() => {
    const container = containerRef.current;
    if (!container) return;
    shouldFollowRef.current = isStreamingRef.current;
    setIsAtBottom(true);
    container.scrollTo({
      top: container.scrollHeight,
      behavior: 'smooth',
    });
  }, [containerRef]);

  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;

    const handleWheel = (event: WheelEvent) => {
      if (event.deltaY <= 0) {
        shouldFollowRef.current = false;
      }
    };

    const stopFollowing = () => {
      shouldFollowRef.current = false;
    };

    const handleScroll = () => {
      const distance = getDistanceFromBottom(container);
      const nearBottom = distance <= AtBottomThresholdPx;
      setIsAtBottom(nearBottom);
      if (isStreamingRef.current && distance <= ReattachBottomThresholdPx) {
        shouldFollowRef.current = true;
      }
    };

    container.addEventListener('wheel', handleWheel, { passive: true });
    container.addEventListener('touchstart', stopFollowing, { passive: true });
    container.addEventListener('pointerdown', stopFollowing);
    container.addEventListener('scroll', handleScroll, { passive: true });

    return () => {
      shouldFollowRef.current = false;
      container.removeEventListener('wheel', handleWheel);
      container.removeEventListener('touchstart', stopFollowing);
      container.removeEventListener('pointerdown', stopFollowing);
      container.removeEventListener('scroll', handleScroll);
    };
  }, [conversationId, containerRef]);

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
    const container = containerRef.current;
    if (!container) return;

    if (shouldFollowRef.current) {
      container.scrollTo({ top: container.scrollHeight });

      if (!isStreaming) {
        shouldFollowRef.current = false;
      }
      return;
    }

    setIsAtBottom(getDistanceFromBottom(container) <= AtBottomThresholdPx);
  }, [messages, isStreaming, containerRef]);

  return {
    isAtBottom,
    startAutoScroll,
    pauseAutoFollow,
    jumpToBottom,
  };
}
