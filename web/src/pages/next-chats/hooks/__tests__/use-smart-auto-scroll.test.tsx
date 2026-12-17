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

      // User expands a historical collapsible block while idle -> scrollHeight grows by 200px.
      container.setScrollHeight(1200);
      act(() => {
        callbacks.forEach((cb) => cb([], {} as ResizeObserver));
      });

      expect(result.current.isAtBottom).toBe(false);
    } finally {
      rafSpy.mockRestore();
      global.ResizeObserver = OriginalRO;
    }
  });
});
