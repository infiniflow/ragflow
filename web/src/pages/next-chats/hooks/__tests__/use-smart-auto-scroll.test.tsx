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
import type { IMessage } from '@/interfaces/database/chat';
import { act, renderHook } from '@testing-library/react';
import { useSmartAutoScroll } from '../use-smart-auto-scroll';

function createScrollContainer(opts: {
  scrollHeight: number;
  clientHeight: number;
  scrollTop: number;
}) {
  const el = document.createElement('div');
  let scrollHeight = opts.scrollHeight;
  let clientHeight = opts.clientHeight;
  let scrollTop = opts.scrollTop;

  Object.defineProperties(el, {
    scrollHeight: {
      get: () => scrollHeight,
      set: (v: number) => {
        scrollHeight = v;
      },
      configurable: true,
    },
    clientHeight: {
      get: () => clientHeight,
      set: (v: number) => {
        clientHeight = v;
      },
      configurable: true,
    },
    scrollTop: {
      get: () => scrollTop,
      set: (v: number) => {
        scrollTop = v;
      },
      configurable: true,
    },
  });

  const scrollTo = jest.fn(({ top }: { top: number }) => {
    scrollTop = top;
  });
  (el as unknown as { scrollTo: typeof scrollTo }).scrollTo = scrollTo;

  return {
    el,
    scrollTo,
    setScrollTop: (v: number) => {
      scrollTop = v;
    },
    setScrollHeight: (v: number) => {
      scrollHeight = v;
    },
  };
}

describe('useSmartAutoScroll', () => {
  it('stays detached on a small upward wheel tick even while within 20px of bottom', () => {
    const container = createScrollContainer({
      scrollHeight: 1000,
      clientHeight: 500,
      scrollTop: 500,
    });
    const containerRef = { current: container.el };
    const msg1: IMessage[] = [
      { id: '1', role: MessageType.Assistant, content: 'chunk 1' },
    ];

    const { result, rerender } = renderHook(
      ({ messages, isStreaming }) =>
        useSmartAutoScroll({
          conversationId: 'conv-1',
          messages,
          isStreaming,
          containerRef,
        }),
      { initialProps: { messages: msg1, isStreaming: true } },
    );

    act(() => {
      result.current.startAutoScroll();
    });
    container.scrollTo.mockClear();

    // Small upward wheel leaves distance = 10px (<= ReattachBottomThresholdPx).
    act(() => {
      container.el.dispatchEvent(new WheelEvent('wheel', { deltaY: -10 }));
      container.setScrollTop(490);
      container.el.dispatchEvent(new Event('scroll'));
    });

    // Next streaming flush must NOT snap back to bottom.
    container.setScrollHeight(1060);
    rerender({
      messages: [
        { id: '1', role: MessageType.Assistant, content: 'chunk 1 chunk 2' },
      ],
      isStreaming: true,
    });

    expect(container.scrollTo).not.toHaveBeenCalled();
  });

  it('keeps following on horizontal wheel scroll (deltaY === 0)', () => {
    const container = createScrollContainer({
      scrollHeight: 1000,
      clientHeight: 500,
      scrollTop: 500,
    });
    const containerRef = { current: container.el };
    const msg1: IMessage[] = [
      { id: '1', role: MessageType.Assistant, content: 'table chunk' },
    ];

    const { result, rerender } = renderHook(
      ({ messages, isStreaming }) =>
        useSmartAutoScroll({
          conversationId: 'conv-1',
          messages,
          isStreaming,
          containerRef,
        }),
      { initialProps: { messages: msg1, isStreaming: true } },
    );

    act(() => {
      result.current.startAutoScroll();
    });
    container.scrollTo.mockClear();

    act(() => {
      container.el.dispatchEvent(
        new WheelEvent('wheel', { deltaX: 40, deltaY: 0 }),
      );
    });

    container.setScrollHeight(1080);
    rerender({
      messages: [
        { id: '1', role: MessageType.Assistant, content: 'table chunk 2' },
      ],
      isStreaming: true,
    });

    expect(container.scrollTo).toHaveBeenCalledWith({ top: 1080 });
  });

  it('keeps following when horizontal panning has a small vertical delta', () => {
    const container = createScrollContainer({
      scrollHeight: 1000,
      clientHeight: 500,
      scrollTop: 500,
    });
    const containerRef = { current: container.el };
    const { result, rerender } = renderHook(
      ({ messages, isStreaming }) =>
        useSmartAutoScroll({
          conversationId: 'conv-1',
          messages,
          isStreaming,
          containerRef,
        }),
      {
        initialProps: {
          messages: [
            { id: '1', role: MessageType.Assistant, content: 'table chunk' },
          ],
          isStreaming: true,
        },
      },
    );

    act(() => {
      result.current.startAutoScroll();
      container.el.dispatchEvent(
        new WheelEvent('wheel', { deltaX: 40, deltaY: 1 }),
      );
    });

    container.setScrollHeight(1080);
    rerender({
      messages: [
        { id: '1', role: MessageType.Assistant, content: 'table chunk 2' },
      ],
      isStreaming: true,
    });

    expect(container.scrollTo).toHaveBeenCalledWith({ top: 1080 });
  });

  it('uses instant bottom scrolling when reduced motion is enabled', () => {
    const originalMatchMedia = window.matchMedia;
    window.matchMedia = jest.fn().mockReturnValue({
      matches: true,
      media: '(prefers-reduced-motion: reduce)',
      addEventListener: jest.fn(),
      removeEventListener: jest.fn(),
    });

    try {
      const container = createScrollContainer({
        scrollHeight: 1000,
        clientHeight: 500,
        scrollTop: 0,
      });
      const { result } = renderHook(() =>
        useSmartAutoScroll({
          conversationId: 'conv-1',
          messages: [],
          isStreaming: false,
          containerRef: { current: container.el },
        }),
      );

      act(() => result.current.jumpToBottom());

      expect(container.scrollTo).toHaveBeenCalledWith({
        top: 1000,
        behavior: 'auto',
      });
    } finally {
      window.matchMedia = originalMatchMedia;
    }
  });

  it('re-attaches auto-follow after scrolling away and returning to bottom', () => {
    const container = createScrollContainer({
      scrollHeight: 1000,
      clientHeight: 500,
      scrollTop: 500,
    });
    const containerRef = { current: container.el };
    const msg1: IMessage[] = [
      { id: '1', role: MessageType.Assistant, content: 'chunk 1' },
    ];

    const { result, rerender } = renderHook(
      ({ messages, isStreaming }) =>
        useSmartAutoScroll({
          conversationId: 'conv-1',
          messages,
          isStreaming,
          containerRef,
        }),
      { initialProps: { messages: msg1, isStreaming: true } },
    );

    act(() => {
      result.current.startAutoScroll();
    });
    container.scrollTo.mockClear();

    // User scrolls far up (> 64px).
    act(() => {
      container.el.dispatchEvent(new WheelEvent('wheel', { deltaY: -120 }));
      container.setScrollTop(300);
      container.el.dispatchEvent(new Event('scroll'));
    });
    expect(result.current.isAtBottom).toBe(false);

    // User scrolls back down to bottom.
    act(() => {
      container.setScrollTop(495);
      container.el.dispatchEvent(new Event('scroll'));
    });
    expect(result.current.isAtBottom).toBe(true);

    container.setScrollHeight(1120);
    rerender({
      messages: [
        { id: '1', role: MessageType.Assistant, content: 'chunk 1 + 2' },
      ],
      isStreaming: true,
    });

    expect(container.scrollTo).toHaveBeenCalledWith({ top: 1120 });
  });

  it('compensates scrollTop on composer resize only when anchored near bottom', () => {
    const callbacks: ResizeObserverCallback[] = [];
    const OriginalRO = global.ResizeObserver;
    global.ResizeObserver = class {
      constructor(cb: ResizeObserverCallback) {
        callbacks.push(cb);
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    };

    try {
      const container = createScrollContainer({
        scrollHeight: 1000,
        clientHeight: 500,
        scrollTop: 500,
      });
      const composer = document.createElement('div');
      let composerHeight = 80;
      Object.defineProperty(composer, 'clientHeight', {
        get: () => composerHeight,
        configurable: true,
      });

      renderHook(() =>
        useSmartAutoScroll({
          conversationId: 'conv-1',
          messages: [],
          isStreaming: false,
          containerRef: { current: container.el },
          composerRef: { current: composer },
        }),
      );

      // Anchored at bottom: composer grows by 40px -> scrollTop increases by 40px.
      composerHeight = 120;
      act(() => {
        callbacks.forEach((cb) => cb([], {} as ResizeObserver));
      });
      expect(container.el.scrollTop).toBe(540);

      // Scrolled up into history: composer shrinks -> scrollTop must stay put.
      container.setScrollTop(100);
      composerHeight = 80;
      act(() => {
        callbacks.forEach((cb) => cb([], {} as ResizeObserver));
      });
      expect(container.el.scrollTop).toBe(100);
    } finally {
      global.ResizeObserver = OriginalRO;
    }
  });

  it('compensates scrollTop even when composer grows by more than 64px in one layout step', () => {
    const callbacks: ResizeObserverCallback[] = [];
    const OriginalRO = global.ResizeObserver;
    global.ResizeObserver = class {
      constructor(cb: ResizeObserverCallback) {
        callbacks.push(cb);
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    };

    try {
      const container = createScrollContainer({
        scrollHeight: 1000,
        clientHeight: 500,
        scrollTop: 500,
      });
      const composer = document.createElement('div');
      let composerHeight = 80;
      Object.defineProperty(composer, 'clientHeight', {
        get: () => composerHeight,
        configurable: true,
      });

      renderHook(() =>
        useSmartAutoScroll({
          conversationId: 'conv-1',
          messages: [],
          isStreaming: false,
          containerRef: { current: container.el },
          composerRef: { current: composer },
        }),
      );

      // Simulate real browser layout when composer grows +120px (> 64px threshold):
      // container.clientHeight shrinks by 120px BEFORE ResizeObserver fires.
      composerHeight = 200;
      Object.defineProperty(container.el, 'clientHeight', {
        get: () => 380,
        configurable: true,
      });

      act(() => {
        callbacks.forEach((cb) => cb([], {} as ResizeObserver));
      });

      expect(container.el.scrollTop).toBe(620);
    } finally {
      global.ResizeObserver = OriginalRO;
    }
  });

  it('auto-follows when a queued turn starts streaming while anchored near bottom', () => {
    const container = createScrollContainer({
      scrollHeight: 1000,
      clientHeight: 500,
      scrollTop: 500,
    });
    const containerRef = { current: container.el };
    const msg1: IMessage[] = [
      { id: '1', role: MessageType.Assistant, content: 'turn 1 done' },
    ];

    const { rerender } = renderHook(
      ({ messages, isStreaming }) =>
        useSmartAutoScroll({
          conversationId: 'conv-1',
          messages,
          isStreaming,
          containerRef,
        }),
      { initialProps: { messages: msg1, isStreaming: false } },
    );

    container.scrollTo.mockClear();

    // Queued message drains into a new stream without calling startAutoScroll().
    container.setScrollHeight(1200);
    rerender({
      messages: [
        ...msg1,
        { id: '2', role: MessageType.User, content: 'queued question' },
        { id: '2', role: MessageType.Assistant, content: 'streaming reply' },
      ],
      isStreaming: true,
    });

    // Subsequent chunk arrives and must follow to bottom.
    container.setScrollHeight(1350);
    rerender({
      messages: [
        ...msg1,
        { id: '2', role: MessageType.User, content: 'queued question' },
        {
          id: '2',
          role: MessageType.Assistant,
          content: 'streaming reply chunk 2',
        },
      ],
      isStreaming: true,
    });

    expect(container.scrollTo).toHaveBeenLastCalledWith({ top: 1350 });
  });

  it('preserves follow request across new-conversation route switch on first send', () => {
    const container = createScrollContainer({
      scrollHeight: 600,
      clientHeight: 500,
      scrollTop: 0,
    });
    const containerRef = { current: container.el };

    const { result, rerender } = renderHook(
      ({ conversationId, messages, isStreaming }) =>
        useSmartAutoScroll({
          conversationId,
          messages,
          isStreaming,
          containerRef,
        }),
      {
        initialProps: {
          conversationId: '',
          messages: [] as IMessage[],
          isStreaming: false,
        },
      },
    );

    // First send requests follow for the newly created conversation before route commits.
    act(() => {
      result.current.startAutoScroll('conv-new');
    });
    container.scrollTo.mockClear();

    // Route switches to 'conv-new' with the live turn already streaming.
    container.setScrollHeight(900);
    rerender({
      conversationId: 'conv-new',
      messages: [
        { id: 'q1', role: MessageType.User, content: 'First question' },
        { id: 'q1', role: MessageType.Assistant, content: 'First chunk' },
      ],
      isStreaming: true,
    });

    // Subsequent growth must stay pinned to bottom.
    container.setScrollHeight(1250);
    rerender({
      conversationId: 'conv-new',
      messages: [
        { id: 'q1', role: MessageType.User, content: 'First question' },
        {
          id: 'q1',
          role: MessageType.Assistant,
          content: 'First chunk + more text',
        },
      ],
      isStreaming: true,
    });

    expect(container.scrollTo).toHaveBeenLastCalledWith({ top: 1250 });
  });

  it('detaches auto-follow on keyboard or scrollbar upward scroll without wheel events', () => {
    const container = createScrollContainer({
      scrollHeight: 1000,
      clientHeight: 500,
      scrollTop: 500,
    });
    const containerRef = { current: container.el };

    const { result, rerender } = renderHook(
      ({ messages, isStreaming }) =>
        useSmartAutoScroll({
          conversationId: 'conv-1',
          messages,
          isStreaming,
          containerRef,
        }),
      {
        initialProps: {
          messages: [
            { id: '1', role: MessageType.Assistant, content: 'chunk 1' },
          ] as IMessage[],
          isStreaming: true,
        },
      },
    );

    act(() => {
      result.current.startAutoScroll('conv-1');
    });
    container.scrollTo.mockClear();

    // Simulate PageUp / ArrowUp / scrollbar drag: scrollTop decreases + scroll fires.
    act(() => {
      container.setScrollTop(350);
      container.el.dispatchEvent(new Event('scroll'));
    });

    // Next 60ms streaming flush must NOT yank the viewport back to bottom.
    container.setScrollHeight(1100);
    rerender({
      messages: [
        { id: '1', role: MessageType.Assistant, content: 'chunk 1 + 2' },
      ],
      isStreaming: true,
    });

    expect(container.scrollTo).not.toHaveBeenCalled();
    expect(result.current.isAtBottom).toBe(false);
  });

  it('updates isAtBottom when idle content grows (e.g. expanding a process block)', () => {
    jest.useFakeTimers();
    const callbacks: ResizeObserverCallback[] = [];
    const OriginalRO = global.ResizeObserver;
    const rafSpy = jest
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((cb) => {
        cb(0);
        return 1;
      });
    global.ResizeObserver = class {
      constructor(cb: ResizeObserverCallback) {
        callbacks.push(cb);
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    };

    try {
      const container = createScrollContainer({
        scrollHeight: 1000,
        clientHeight: 500,
        scrollTop: 500,
      });
      const contentChild = document.createElement('div');
      container.el.appendChild(contentChild);

      const { result } = renderHook(() =>
        useSmartAutoScroll({
          conversationId: 'conv-1',
          messages: [{ id: '1', role: MessageType.Assistant, content: 'done' }],
          isStreaming: false,
          containerRef: { current: container.el },
        }),
      );

      expect(result.current.isAtBottom).toBe(true);

      // Let the initial populated-reset bottom-settle window expire.
      act(() => {
        jest.advanceTimersByTime(400);
      });

      // User expands a historical collapsible block while idle -> scrollHeight grows by 200px.
      container.setScrollHeight(1200);
      act(() => {
        callbacks.forEach((cb) => cb([], {} as ResizeObserver));
      });

      expect(result.current.isAtBottom).toBe(false);
    } finally {
      rafSpy.mockRestore();
      global.ResizeObserver = OriginalRO;
      jest.useRealTimers();
    }
  });

  it('smoothly glides a newly sent user message to the top and shrinks the trailing spacer as the answer streams', () => {
    let now = 1000;
    const nowSpy = jest.spyOn(performance, 'now').mockImplementation(() => now);
    const rafQueue: FrameRequestCallback[] = [];
    const rafSpy = jest
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((cb) => {
        rafQueue.push(cb);
        return rafQueue.length;
      });
    const cancelSpy = jest
      .spyOn(window, 'cancelAnimationFrame')
      .mockImplementation(() => {});

    try {
      const container = createScrollContainer({
        scrollHeight: 1400,
        clientHeight: 600,
        scrollTop: 800,
      });
      const containerRef = { current: container.el };
      const spacer = document.createElement('div');
      const spacerRef = { current: spacer };

      let totalSize = 1400;
      const measurements: Array<{ start: number; size: number; end: number }> =
        [
          { start: 0, size: 700, end: 700 },
          { start: 700, size: 700, end: 1400 },
        ];
      const virtualizer = {
        getTotalSize: () => totalSize,
        get measurementsCache() {
          return measurements;
        },
      } as unknown as Parameters<typeof useSmartAutoScroll>[0]['virtualizer'];

      const initialMessages: IMessage[] = [
        { id: 'u1', role: MessageType.User, content: 'Old Q' },
        { id: 'a1', role: MessageType.Assistant, content: 'Old A' },
      ];

      const { result, rerender } = renderHook(
        ({ messages, isStreaming }) =>
          useSmartAutoScroll({
            conversationId: 'conv-1',
            messages,
            isStreaming,
            containerRef,
            trailingSpacerRef: spacerRef,
            virtualizer,
          }),
        { initialProps: { messages: initialMessages, isStreaming: false } },
      );

      // Submit new question 'u2': user message (80px) + assistant placeholder (40px).
      act(() => {
        result.current.scrollNewTurnToTop('conv-1', 'u2');
      });

      totalSize = 1520;
      measurements.push(
        { start: 1400, size: 80, end: 1480 },
        { start: 1480, size: 40, end: 1520 },
      );
      // With spacer = 600 - 120 = 480, total scrollHeight = 1520 + 480 = 2000 (max scrollTop = 1400).
      container.setScrollHeight(2000);

      rerender({
        messages: [
          ...initialMessages,
          {
            id: 'u2',
            clientKey: 'u2',
            role: MessageType.User,
            content: 'New Q',
          },
          {
            id: 'u2',
            clientKey: 'u2',
            role: MessageType.Assistant,
            content: '',
          },
        ],
        isStreaming: true,
      });

      // Spacer sized synchronously so target userStart=1400 is reachable.
      expect(spacer.style.height).toBe('480px');
      expect(rafQueue.length).toBe(1);

      // Mid-animation frame (~150ms): scrollTop glides monotonically toward 1400.
      now = 1150;
      act(() => {
        rafQueue.shift()?.(now);
      });
      expect(container.el.scrollTop).toBeGreaterThan(800);
      expect(container.el.scrollTop).toBeLessThan(1400);

      // Final frame (>= duration): lands cleanly at userStart=1400.
      now = 1600;
      act(() => {
        rafQueue.shift()?.(now);
      });
      expect(container.el.scrollTop).toBe(1400);
      expect(result.current.isAtBottom).toBe(true);

      // Streaming answer grows by +200px (turnHeight=320px): spacer shrinks to 280px,
      // scrollHeight remains 2000px and scrollTop stays pinned at 1400px with zero movement.
      totalSize = 1720;
      measurements[3] = { start: 1480, size: 240, end: 1720 };
      rerender({
        messages: [
          ...initialMessages,
          {
            id: 'u2',
            clientKey: 'u2',
            role: MessageType.User,
            content: 'New Q',
          },
          {
            id: 'u2',
            clientKey: 'u2',
            role: MessageType.Assistant,
            content: 'Streaming chunk...',
          },
        ],
        isStreaming: true,
      });
      expect(spacer.style.height).toBe('280px');
      expect(container.el.scrollTop).toBe(1400);
      expect(result.current.isAtBottom).toBe(true);

      // Answer grows beyond one viewport (turnHeight=800px > 600px):
      // spacer clamps to 0px, scrollTop stays at user question (1400px),
      // and isAtBottom flips to false so the jump-to-bottom button appears.
      totalSize = 2200;
      measurements[3] = { start: 1480, size: 720, end: 2200 };
      container.setScrollHeight(2200);
      rerender({
        messages: [
          ...initialMessages,
          {
            id: 'u2',
            clientKey: 'u2',
            role: MessageType.User,
            content: 'New Q',
          },
          {
            id: 'u2',
            clientKey: 'u2',
            role: MessageType.Assistant,
            content: 'Very long streaming answer...',
          },
        ],
        isStreaming: true,
      });
      expect(spacer.style.height).toBe('0px');
      expect(container.el.scrollTop).toBe(1400);
      expect(result.current.isAtBottom).toBe(false);
    } finally {
      nowSpy.mockRestore();
      rafSpy.mockRestore();
      cancelSpy.mockRestore();
    }
  });

  it('cancels the in-flight turn-top glide immediately when the user wheels upward', () => {
    let now = 2000;
    const nowSpy = jest.spyOn(performance, 'now').mockImplementation(() => now);
    const rafQueue: FrameRequestCallback[] = [];
    const rafSpy = jest
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((cb) => {
        rafQueue.push(cb);
        return rafQueue.length;
      });
    const cancelSpy = jest
      .spyOn(window, 'cancelAnimationFrame')
      .mockImplementation(() => {});

    try {
      const container = createScrollContainer({
        scrollHeight: 1800,
        clientHeight: 600,
        scrollTop: 600,
      });
      const containerRef = { current: container.el };
      const spacer = document.createElement('div');
      const spacerRef = { current: spacer };
      const virtualizer = {
        getTotalSize: () => 1320,
        measurementsCache: [
          { start: 0, size: 1200, end: 1200 },
          { start: 1200, size: 80, end: 1280 },
          { start: 1280, size: 40, end: 1320 },
        ],
      } as unknown as Parameters<typeof useSmartAutoScroll>[0]['virtualizer'];

      const { result, rerender } = renderHook(
        ({ messages, isStreaming }) =>
          useSmartAutoScroll({
            conversationId: 'conv-1',
            messages,
            isStreaming,
            containerRef,
            trailingSpacerRef: spacerRef,
            virtualizer,
          }),
        {
          initialProps: {
            messages: [
              { id: 'a0', role: MessageType.Assistant, content: 'old' },
            ] as IMessage[],
            isStreaming: false,
          },
        },
      );

      act(() => {
        result.current.scrollNewTurnToTop('conv-1', 'u2');
      });

      rerender({
        messages: [
          { id: 'a0', role: MessageType.Assistant, content: 'old' },
          { id: 'u2', clientKey: 'u2', role: MessageType.User, content: 'q2' },
          {
            id: 'u2',
            clientKey: 'u2',
            role: MessageType.Assistant,
            content: '',
          },
        ],
        isStreaming: true,
      });

      // Step one frame partway through the animation.
      now = 2100;
      act(() => {
        rafQueue.shift()?.(now);
      });
      const midTop = container.el.scrollTop;
      expect(midTop).toBeGreaterThan(600);
      expect(midTop).toBeLessThan(1200);

      // User wheels up mid-animation -> must cancel immediately.
      act(() => {
        container.el.dispatchEvent(new WheelEvent('wheel', { deltaY: -40 }));
      });
      expect(cancelSpy).toHaveBeenCalled();

      // Any queued callback is a no-op once cancelled.
      now = 2600;
      act(() => {
        rafQueue.shift()?.(now);
      });
      expect(container.el.scrollTop).toBe(midTop);
    } finally {
      nowSpy.mockRestore();
      rafSpy.mockRestore();
      cancelSpy.mockRestore();
    }
  });

  it('preserves scrollNewTurnToTop across a new-conversation route switch and clears spacer on switch away', () => {
    const originalMatchMedia = window.matchMedia;
    // Enable reduced motion so scrollNewTurnToTop snaps synchronously for assertion.
    window.matchMedia = jest.fn().mockReturnValue({
      matches: true,
      media: '(prefers-reduced-motion: reduce)',
      addEventListener: jest.fn(),
      removeEventListener: jest.fn(),
    });

    try {
      const container = createScrollContainer({
        scrollHeight: 700,
        clientHeight: 600,
        scrollTop: 0,
      });
      const containerRef = { current: container.el };
      const spacer = document.createElement('div');
      const spacerRef = { current: spacer };
      const virtualizer = {
        getTotalSize: () => 220,
        measurementsCache: [
          { start: 0, size: 100, end: 100 }, // prologue
          { start: 100, size: 80, end: 180 }, // first user question
          { start: 180, size: 40, end: 220 }, // assistant placeholder
        ],
      } as unknown as Parameters<typeof useSmartAutoScroll>[0]['virtualizer'];

      const { result, rerender } = renderHook(
        ({ conversationId, messages, isStreaming }) =>
          useSmartAutoScroll({
            conversationId,
            messages,
            isStreaming,
            containerRef,
            trailingSpacerRef: spacerRef,
            virtualizer,
          }),
        {
          initialProps: {
            conversationId: '',
            messages: [] as IMessage[],
            isStreaming: false,
          },
        },
      );

      act(() => {
        result.current.scrollNewTurnToTop('conv-new', 'q1');
      });

      rerender({
        conversationId: 'conv-new',
        messages: [
          { id: 'p0', role: MessageType.Assistant, content: 'Welcome!' },
          { id: 'q1', clientKey: 'q1', role: MessageType.User, content: 'Hi' },
          {
            id: 'q1',
            clientKey: 'q1',
            role: MessageType.Assistant,
            content: '',
          },
        ],
        isStreaming: true,
      });

      expect(spacer.style.height).toBe('480px');
      expect(container.el.scrollTop).toBe(100);

      // Switching to another historical conversation must clear the trailing spacer.
      rerender({
        conversationId: 'conv-other',
        messages: [
          { id: 'old-u', role: MessageType.User, content: 'History' },
          { id: 'old-a', role: MessageType.Assistant, content: 'Answer' },
        ],
        isStreaming: false,
      });
      expect(spacer.style.height).toBe('0px');
    } finally {
      window.matchMedia = originalMatchMedia;
    }
  });

  it('scrolls to the bottom when a conversation hydrates history asynchronously after mount and stays pinned while tail items measure', () => {
    const callbacks: ResizeObserverCallback[] = [];
    const OriginalRO = global.ResizeObserver;
    const rafSpy = jest
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((cb) => {
        cb(0);
        return 1;
      });
    global.ResizeObserver = class {
      constructor(cb: ResizeObserverCallback) {
        callbacks.push(cb);
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    };

    try {
      const container = createScrollContainer({
        scrollHeight: 0,
        clientHeight: 500,
        scrollTop: 0,
      });
      const contentChild = document.createElement('div');
      container.el.appendChild(contentChild);
      const containerRef = { current: container.el };
      const scrollToEnd = jest.fn();
      const virtualizer = {
        scrollToEnd,
      } as unknown as Parameters<typeof useSmartAutoScroll>[0]['virtualizer'];

      const { result, rerender } = renderHook(
        ({ messages, isStreaming }) =>
          useSmartAutoScroll({
            conversationId: 'conv-history',
            messages,
            isStreaming,
            containerRef,
            virtualizer,
          }),
        { initialProps: { messages: [] as IMessage[], isStreaming: false } },
      );

      // Async history hydration arrives at estimated virtualizer heights (2400px).
      container.setScrollHeight(2400);
      rerender({
        messages: [
          { id: 'u1', role: MessageType.User, content: 'Old Q' },
          { id: 'a1', role: MessageType.Assistant, content: 'Long history A' },
        ],
        isStreaming: false,
      });

      expect(scrollToEnd).not.toHaveBeenCalled();
      expect(container.scrollTo).toHaveBeenCalledWith({ top: 2400 });
      expect(result.current.isAtBottom).toBe(true);

      // Tail items mount and measure taller than 160px estimate -> scrollHeight grows to 3100px.
      container.setScrollHeight(3100);
      act(() => {
        callbacks.forEach((cb) => cb([], {} as ResizeObserver));
      });
      expect(container.scrollTo).toHaveBeenLastCalledWith({ top: 3100 });
      expect(result.current.isAtBottom).toBe(true);

      // Once user wheels upward, settle pinning stops immediately.
      container.scrollTo.mockClear();
      act(() => {
        container.el.dispatchEvent(new WheelEvent('wheel', { deltaY: -80 }));
        container.setScrollTop(2400);
        container.el.dispatchEvent(new Event('scroll'));
      });
      container.setScrollHeight(3300);
      act(() => {
        callbacks.forEach((cb) => cb([], {} as ResizeObserver));
      });
      expect(container.scrollTo).not.toHaveBeenCalled();
      expect(result.current.isAtBottom).toBe(false);
    } finally {
      rafSpy.mockRestore();
      global.ResizeObserver = OriginalRO;
    }
  });

  it('re-attaches live follow when keyboard navigation (e.g. End) scrolls down to bottom after a small upward wheel', () => {
    const container = createScrollContainer({
      scrollHeight: 1000,
      clientHeight: 500,
      scrollTop: 500,
    });
    const containerRef = { current: container.el };

    const { rerender } = renderHook(
      ({ messages, isStreaming }) =>
        useSmartAutoScroll({
          conversationId: 'conv-end-key',
          messages,
          isStreaming,
          containerRef,
        }),
      {
        initialProps: {
          messages: [
            { id: '1', role: MessageType.Assistant, content: 'chunk 1' },
          ] as IMessage[],
          isStreaming: true,
        },
      },
    );

    container.scrollTo.mockClear();

    // Small upward wheel within the 20px zone sets suppressReattachRef.
    act(() => {
      container.el.dispatchEvent(new WheelEvent('wheel', { deltaY: -10 }));
      container.setScrollTop(490);
      container.el.dispatchEvent(new Event('scroll'));
    });

    // User presses End: scrollTop moves down to 500 -> clears suppression and re-attaches.
    act(() => {
      container.setScrollTop(500);
      container.el.dispatchEvent(new Event('scroll'));
    });

    container.setScrollHeight(1120);
    rerender({
      messages: [
        { id: '1', role: MessageType.Assistant, content: 'chunk 1 + 2' },
      ],
      isStreaming: true,
    });
    expect(container.scrollTo).toHaveBeenCalledWith({ top: 1120 });
  });

  it('immediately follows chunks when mounting into an already-streaming conversation', () => {
    const container = createScrollContainer({
      scrollHeight: 1200,
      clientHeight: 500,
      scrollTop: 700,
    });
    const containerRef = { current: container.el };

    const { rerender } = renderHook(
      ({ messages, isStreaming }) =>
        useSmartAutoScroll({
          conversationId: 'conv-live',
          messages,
          isStreaming,
          containerRef,
        }),
      {
        initialProps: {
          messages: [
            { id: 'u1', role: MessageType.User, content: 'Q' },
            { id: 'a1', role: MessageType.Assistant, content: 'Chunk 1' },
          ] as IMessage[],
          isStreaming: true,
        },
      },
    );

    container.scrollTo.mockClear();

    container.setScrollHeight(1420);
    rerender({
      messages: [
        { id: 'u1', role: MessageType.User, content: 'Q' },
        { id: 'a1', role: MessageType.Assistant, content: 'Chunk 1 + 2' },
      ],
      isStreaming: true,
    });

    expect(container.scrollTo).toHaveBeenCalledWith({ top: 1420 });
  });

  it('stays pinned to the bottom when the composer shrinks during live auto-follow', () => {
    const callbacks: ResizeObserverCallback[] = [];
    const OriginalRO = global.ResizeObserver;
    global.ResizeObserver = class {
      constructor(cb: ResizeObserverCallback) {
        callbacks.push(cb);
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    };

    try {
      const container = createScrollContainer({
        scrollHeight: 1200,
        clientHeight: 400,
        scrollTop: 800,
      });
      const containerRef = { current: container.el };
      const composer = document.createElement('div');
      let composerHeight = 200;
      Object.defineProperty(composer, 'clientHeight', {
        get: () => composerHeight,
        configurable: true,
      });

      const { rerender } = renderHook(
        ({ messages, isStreaming }) =>
          useSmartAutoScroll({
            conversationId: 'conv-shrink',
            messages,
            isStreaming,
            containerRef,
            composerRef: { current: composer },
          }),
        {
          initialProps: {
            messages: [
              { id: 'a1', role: MessageType.Assistant, content: 'Live...' },
            ] as IMessage[],
            isStreaming: true,
          },
        },
      );

      // Composer shrinks by 120px (e.g. queue bar disappears): browser expands
      // container.clientHeight and clamps scrollTop to 680 before observer fires.
      composerHeight = 80;
      Object.defineProperty(container.el, 'clientHeight', {
        get: () => 520,
        configurable: true,
      });
      container.setScrollTop(680);
      container.scrollTo.mockClear();

      act(() => {
        callbacks.forEach((cb) => cb([], {} as ResizeObserver));
      });

      // Must pin to scrollHeight rather than subtracting delta again and detaching.
      expect(container.scrollTo).toHaveBeenCalledWith({ top: 1200 });

      container.setScrollHeight(1360);
      rerender({
        messages: [
          { id: 'a1', role: MessageType.Assistant, content: 'Live... more' },
        ],
        isStreaming: true,
      });
      expect(container.scrollTo).toHaveBeenLastCalledWith({ top: 1360 });
    } finally {
      global.ResizeObserver = OriginalRO;
    }
  });

  it('keeps a detached reader within 64px from being yanked on composer shrink or queued turn start', () => {
    const callbacks: ResizeObserverCallback[] = [];
    const OriginalRO = global.ResizeObserver;
    global.ResizeObserver = class {
      constructor(cb: ResizeObserverCallback) {
        callbacks.push(cb);
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    };

    try {
      const container = createScrollContainer({
        scrollHeight: 1000,
        clientHeight: 500,
        scrollTop: 500,
      });
      const composer = document.createElement('div');
      let composerHeight = 140;
      Object.defineProperty(composer, 'clientHeight', {
        get: () => composerHeight,
        configurable: true,
      });

      const containerRef = { current: container.el };
      const composerRef = { current: composer };
      const initialMessages: IMessage[] = [
        { id: 'a1', role: MessageType.Assistant, content: 'Turn 1' },
      ];

      const { rerender } = renderHook(
        ({ messages, isStreaming }) =>
          useSmartAutoScroll({
            conversationId: 'conv-detach-30px',
            messages,
            isStreaming,
            containerRef,
            composerRef,
          }),
        { initialProps: { messages: initialMessages, isStreaming: false } },
      );

      // Reader scrolls 30px upward: still within 64px button threshold, > 20px reattach threshold.
      act(() => {
        container.el.dispatchEvent(new WheelEvent('wheel', { deltaY: -30 }));
        container.setScrollTop(470);
        container.el.dispatchEvent(new Event('scroll'));
      });
      container.scrollTo.mockClear();

      // Composer shrinks by 40px: detached reader must stay at 470, not jump to bottom.
      composerHeight = 100;
      act(() => {
        callbacks.forEach((cb) => cb([], {} as ResizeObserver));
      });
      expect(container.el.scrollTop).toBe(470);

      // Queued turn starts streaming: detached reader must NOT be auto-scrolled.
      container.setScrollHeight(1200);
      rerender({
        messages: [
          ...initialMessages,
          { id: 'u2', role: MessageType.User, content: 'Queued Q' },
          { id: 'u2', role: MessageType.Assistant, content: 'Streaming' },
        ],
        isStreaming: true,
      });
      expect(container.scrollTo).not.toHaveBeenCalled();
    } finally {
      global.ResizeObserver = OriginalRO;
    }
  });

  it('keeps live follow paused when a timeline jump clamps to the bottom', () => {
    const container = createScrollContainer({
      scrollHeight: 1000,
      clientHeight: 500,
      scrollTop: 300,
    });
    const containerRef = { current: container.el };

    const { result, rerender } = renderHook(
      ({ messages, isStreaming }) =>
        useSmartAutoScroll({
          conversationId: 'conv-timeline-jump',
          messages,
          isStreaming,
          containerRef,
        }),
      {
        initialProps: {
          messages: [
            { id: 'u1', role: MessageType.User, content: 'Newest Q' },
            { id: 'u1', role: MessageType.Assistant, content: 'Short reply' },
          ] as IMessage[],
          isStreaming: true,
        },
      },
    );

    container.scrollTo.mockClear();

    // Timeline jump pauses auto-follow and scrolls downward, clamping at bottom.
    act(() => {
      result.current.pauseAutoFollow();
      container.setScrollTop(500);
      container.el.dispatchEvent(new Event('scroll'));
    });

    // Keydown inside an editable input must NOT clear the timeline jump guard.
    const input = document.createElement('input');
    document.body.appendChild(input);
    act(() => {
      input.dispatchEvent(
        new KeyboardEvent('keydown', { key: ' ', bubbles: true }),
      );
      container.setScrollTop(500);
      container.el.dispatchEvent(new Event('scroll'));
    });
    input.remove();

    // Next streaming chunk must NOT move the viewport.
    container.setScrollHeight(1120);
    rerender({
      messages: [
        { id: 'u1', role: MessageType.User, content: 'Newest Q' },
        {
          id: 'u1',
          role: MessageType.Assistant,
          content: 'Short reply + more',
        },
      ],
      isStreaming: true,
    });
    expect(container.scrollTo).not.toHaveBeenCalled();

    // Pressing End + scrolling down clears the programmatic jump guard and re-attaches.
    act(() => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'End' }));
      container.setScrollTop(620);
      container.el.dispatchEvent(new Event('scroll'));
    });

    container.setScrollHeight(1240);
    rerender({
      messages: [
        { id: 'u1', role: MessageType.User, content: 'Newest Q' },
        {
          id: 'u1',
          role: MessageType.Assistant,
          content: 'Short reply + more + final',
        },
      ],
      isStreaming: true,
    });
    expect(container.scrollTo).toHaveBeenCalledWith({ top: 1240 });
  });

  it('follows a restored reply arriving via idle poll only when anchored at the tail', () => {
    const container = createScrollContainer({
      scrollHeight: 1000,
      clientHeight: 500,
      scrollTop: 500,
    });
    const containerRef = { current: container.el };

    const { rerender } = renderHook(
      ({ messages }) =>
        useSmartAutoScroll({
          conversationId: 'conv-restored',
          messages,
          isStreaming: false,
          containerRef,
        }),
      {
        initialProps: {
          messages: [
            { id: 'u1', role: MessageType.User, content: 'Running turn' },
          ] as IMessage[],
        },
      },
    );

    container.scrollTo.mockClear();

    // Poll delivers completed assistant reply while isStreaming remains false.
    container.setScrollHeight(1300);
    rerender({
      messages: [
        { id: 'u1', role: MessageType.User, content: 'Running turn' },
        { id: 'u1', role: MessageType.Assistant, content: 'Saved answer' },
      ],
    });
    expect(container.scrollTo).toHaveBeenCalledWith({ top: 1300 });

    // Detached reader is NOT moved when another idle append arrives.
    container.scrollTo.mockClear();
    act(() => {
      container.el.dispatchEvent(new WheelEvent('wheel', { deltaY: -100 }));
      container.setScrollTop(200);
      container.el.dispatchEvent(new Event('scroll'));
    });

    container.setScrollHeight(1600);
    rerender({
      messages: [
        { id: 'u1', role: MessageType.User, content: 'Running turn' },
        { id: 'u1', role: MessageType.Assistant, content: 'Saved answer' },
        { id: 'u2', role: MessageType.User, content: 'Another' },
      ],
    });
    expect(container.scrollTo).not.toHaveBeenCalled();
  });

  it('keeps a populated idle conversation pinned while its last row grows during the reset settle window', () => {
    const callbacks: ResizeObserverCallback[] = [];
    const OriginalRO = global.ResizeObserver;
    const rafSpy = jest
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((cb) => {
        cb(0);
        return 1;
      });
    global.ResizeObserver = class {
      constructor(cb: ResizeObserverCallback) {
        callbacks.push(cb);
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    };

    try {
      const container = createScrollContainer({
        scrollHeight: 1000,
        clientHeight: 500,
        scrollTop: 500,
      });
      const contentChild = document.createElement('div');
      container.el.appendChild(contentChild);

      renderHook(() =>
        useSmartAutoScroll({
          conversationId: 'conv-populated-idle',
          messages: [
            { id: 'u1', role: MessageType.User, content: 'Q' },
            { id: 'a1', role: MessageType.Assistant, content: 'Image reply' },
          ],
          isStreaming: false,
          containerRef: { current: container.el },
        }),
      );

      container.scrollTo.mockClear();
      // Late image load grows the last row within the settle window.
      container.setScrollHeight(1250);
      act(() => {
        callbacks.forEach((cb) => cb([], {} as ResizeObserver));
      });
      expect(container.scrollTo).toHaveBeenCalledWith({ top: 1250 });
    } finally {
      rafSpy.mockRestore();
      global.ResizeObserver = OriginalRO;
    }
  });

  it('clears tail ownership when a pinned answer grows past the viewport so a queued turn does not yank the reader', () => {
    const originalMatchMedia = window.matchMedia;
    window.matchMedia = jest.fn().mockReturnValue({
      matches: true,
      media: '(prefers-reduced-motion: reduce)',
      addEventListener: jest.fn(),
      removeEventListener: jest.fn(),
    });

    try {
      const container = createScrollContainer({
        scrollHeight: 1400,
        clientHeight: 600,
        scrollTop: 800,
      });
      const containerRef = { current: container.el };
      const spacer = document.createElement('div');
      const spacerRef = { current: spacer };

      let totalSize = 1520;
      const measurements: Array<{ start: number; size: number; end: number }> =
        [
          { start: 0, size: 1400, end: 1400 },
          { start: 1400, size: 80, end: 1480 },
          { start: 1480, size: 40, end: 1520 },
        ];
      const virtualizer = {
        getTotalSize: () => totalSize,
        get measurementsCache() {
          return measurements;
        },
      } as unknown as Parameters<typeof useSmartAutoScroll>[0]['virtualizer'];

      const baseMessages: IMessage[] = [
        { id: 'a0', role: MessageType.Assistant, content: 'Old' },
      ];

      const { result, rerender } = renderHook(
        ({ messages, isStreaming }) =>
          useSmartAutoScroll({
            conversationId: 'conv-pinned-overflow',
            messages,
            isStreaming,
            containerRef,
            trailingSpacerRef: spacerRef,
            virtualizer,
          }),
        { initialProps: { messages: baseMessages, isStreaming: false } },
      );

      act(() => {
        result.current.scrollNewTurnToTop('conv-pinned-overflow', 'u1');
      });

      container.setScrollHeight(2000);
      rerender({
        messages: [
          ...baseMessages,
          { id: 'u1', clientKey: 'u1', role: MessageType.User, content: 'Q1' },
          {
            id: 'u1',
            clientKey: 'u1',
            role: MessageType.Assistant,
            content: '',
          },
        ],
        isStreaming: true,
      });
      expect(container.el.scrollTop).toBe(1400);

      // Pinned answer grows past one viewport without changing scrollTop.
      totalSize = 2400;
      measurements[2] = { start: 1480, size: 920, end: 2400 };
      container.setScrollHeight(2400);
      rerender({
        messages: [
          ...baseMessages,
          { id: 'u1', clientKey: 'u1', role: MessageType.User, content: 'Q1' },
          {
            id: 'u1',
            clientKey: 'u1',
            role: MessageType.Assistant,
            content: 'Long answer beyond viewport',
          },
        ],
        isStreaming: false,
      });
      expect(result.current.isAtBottom).toBe(false);

      // Queued turn starts streaming: reader is still reading Q1's long answer
      // and must NOT be glided away to Q2.
      totalSize = 2520;
      measurements.push(
        { start: 2400, size: 80, end: 2480 },
        { start: 2480, size: 40, end: 2520 },
      );
      container.setScrollHeight(2520);
      rerender({
        messages: [
          ...baseMessages,
          { id: 'u1', clientKey: 'u1', role: MessageType.User, content: 'Q1' },
          {
            id: 'u1',
            clientKey: 'u1',
            role: MessageType.Assistant,
            content: 'Long answer beyond viewport',
          },
          { id: 'u2', clientKey: 'u2', role: MessageType.User, content: 'Q2' },
          {
            id: 'u2',
            clientKey: 'u2',
            role: MessageType.Assistant,
            content: '',
          },
        ],
        isStreaming: true,
      });

      expect(container.el.scrollTop).toBe(1400);
    } finally {
      window.matchMedia = originalMatchMedia;
    }
  });
});
