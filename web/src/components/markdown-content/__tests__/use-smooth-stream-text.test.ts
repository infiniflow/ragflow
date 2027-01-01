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

import {
  advanceStreamCursor,
  useSmoothStreamText,
} from '../use-smooth-stream-text';
import { act, renderHook } from '@testing-library/react';

describe('advanceStreamCursor', () => {
  it('does not split citation markers across frames', () => {
    const text = '共青城东站 [ID:12] 查不到';
    const next = advanceStreamCursor(text, 6, 3);
    expect(text.slice(0, next)).toBe('共青城东站 [ID:12]');
  });

  it('does not split markdown bold delimiters', () => {
    const text = '结果 **查不到**';
    const next = advanceStreamCursor(text, 3, 1);
    expect(text.slice(0, next)).toBe('结果 **');
  });

  it('does not split surrogate pairs', () => {
    const text = 'Hi 🚀 ok';
    const next = advanceStreamCursor(text, 3, 1);
    expect(text.slice(0, next)).toBe('Hi 🚀');
  });
});

describe('useSmoothStreamText', () => {
  it('returns full content immediately when not loading', () => {
    const { result } = renderHook(() =>
      useSmoothStreamText('Complete answer text', false),
    );
    expect(result.current.text).toBe('Complete answer text');
  });

  it('starts from character 0 for a short initial streaming chunk', () => {
    const { result } = renderHook(() =>
      useSmoothStreamText('First streamed chunk', true),
    );
    expect(result.current.text).toBe('');
  });

  it('does not replay a long already-streamed transcript when mounting mid-stream', () => {
    const longText = 'A'.repeat(200);
    const { result } = renderHook(() => useSmoothStreamText(longText, true));
    expect(result.current.text).toBe(longText);
  });

  it('reveals a burst at the same pace on different refresh rates', () => {
    let frame: FrameRequestCallback;
    const raf = jest
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((callback) => {
        frame = callback;
        return 1;
      });
    const clock = jest.spyOn(performance, 'now').mockReturnValue(0);
    const measure = (interval: number) => {
      const { result, unmount } = renderHook(() =>
        useSmoothStreamText('文'.repeat(100), true),
      );
      for (let time = interval; time <= 96; time += interval) {
        act(() => frame(time));
      }
      unmount();
      return result.current.text.length;
    };
    try {
      const normal = measure(16);
      expect(normal).toBeGreaterThan(0);
      expect(normal).toBeLessThan(100);
      expect(Math.abs(measure(8) - normal)).toBeLessThanOrEqual(2);
      expect(Math.abs(measure(32) - normal)).toBeLessThanOrEqual(2);
    } finally {
      raf.mockRestore();
      clock.mockRestore();
    }
  });

  it.each([true, false])(
    'shows a replacement intact with loading=%s',
    (loading) => {
      jest.useFakeTimers();
      try {
        const { result, rerender } = renderHook(
          ({ text, live }) => useSmoothStreamText(text, live),
          { initialProps: { text: '核对中', live: true } },
        );
        act(() => {
          jest.advanceTimersByTime(64);
        });
        expect(result.current.text).toBe('核对中');
        const text = '结果🚄 原表中两条记录完全一致。';
        rerender({ text, live: loading });
        expect(result.current.text).toBe(text);
      } finally {
        jest.useRealTimers();
      }
    },
  );

  it('finishes a pending burst smoothly when the terminal frame arrives', () => {
    jest.useFakeTimers();
    try {
      const text = '最后一批回复'.repeat(12);
      const { result, rerender } = renderHook(
        ({ loading }) => useSmoothStreamText(text, loading),
        { initialProps: { loading: true } },
      );
      rerender({ loading: false });
      expect(result.current.revealing).toBe(true);
      act(() => {
        jest.advanceTimersByTime(64);
      });
      expect(result.current.text.length).toBeGreaterThan(0);
      expect(result.current.text.length).toBeLessThan(text.length);
      act(() => {
        jest.advanceTimersByTime(120);
      });
      expect(result.current).toEqual({ text, active: false, revealing: false });
    } finally {
      jest.useRealTimers();
    }
  });

  it('keeps revealing a chunk received in the same frame that catches up', () => {
    jest.useFakeTimers();
    try {
      const { result, rerender } = renderHook(
        (text: string) => useSmoothStreamText(text, true),
        { initialProps: 'A' },
      );
      act(() => {
        jest.advanceTimersByTime(16);
        rerender('ABC');
      });
      act(() => {
        jest.advanceTimersByTime(64);
      });
      expect(result.current.text).toBe('ABC');
    } finally {
      jest.useRealTimers();
    }
  });

  it('sleeps when caught up and wakes for new content', () => {
    jest.useFakeTimers();
    try {
      const { result, rerender } = renderHook(
        ({ text, loading }) => useSmoothStreamText(text, loading),
        { initialProps: { text: '', loading: true } },
      );
      expect(jest.getTimerCount()).toBe(0);
      rerender({ text: 'Hello', loading: true });
      expect(jest.getTimerCount()).toBe(1);
      act(() => {
        jest.advanceTimersByTime(100);
      });
      expect(result.current.text).toBe('Hello');
      expect(jest.getTimerCount()).toBe(0);

      rerender({ text: 'Hello world', loading: true });
      expect(jest.getTimerCount()).toBe(1);
      rerender({ text: 'Hello world', loading: false });
      expect(result.current.text).toBe('Hello world');
      rerender({ text: 'Hello world', loading: true });
      expect(result.current.text).toBe('Hello world');
      expect(jest.getTimerCount()).toBe(0);
    } finally {
      jest.useRealTimers();
    }
  });

  it('starts a new answer from zero after a tool archives the previous answer', () => {
    jest.useFakeTimers();
    try {
      const { result, rerender } = renderHook(
        (text: string) => useSmoothStreamText(text, true),
        { initialProps: 'Intermediate answer text' },
      );
      act(() => {
        jest.advanceTimersByTime(400);
      });
      expect(result.current.text).toBe('Intermediate answer text');
      rerender('');
      expect(result.current.text).toBe('');
      rerender('Final answer');
      expect(result.current.text).toBe('');
      act(() => {
        jest.advanceTimersByTime(32);
      });
      expect(result.current.text.length).toBeGreaterThan(0);
      expect(result.current.text.length).toBeLessThan('Final answer'.length);
      act(() => {
        jest.advanceTimersByTime(200);
      });
      expect(result.current.text).toBe('Final answer');
    } finally {
      jest.useRealTimers();
    }
  });
});
