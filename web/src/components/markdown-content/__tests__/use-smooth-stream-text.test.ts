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
    expect(result.current).toBe('Complete answer text');
  });

  it('starts from character 0 for a short initial streaming chunk', () => {
    const { result } = renderHook(() =>
      useSmoothStreamText('First streamed chunk', true),
    );
    expect(result.current).toBe('');
  });

  it('does not replay a long already-streamed transcript when mounting mid-stream', () => {
    const longText = 'A'.repeat(200);
    const { result } = renderHook(() => useSmoothStreamText(longText, true));
    expect(result.current).toBe(longText);
  });

  it('stops scheduling rAF frames once caught up and wakes when new content arrives', () => {
    const queue: FrameRequestCallback[] = [];
    const rafSpy = jest
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((cb) => {
        queue.push(cb);
        return queue.length;
      });
    const cancelSpy = jest
      .spyOn(window, 'cancelAnimationFrame')
      .mockImplementation(() => {});

    try {
      const { result, rerender } = renderHook(
        ({ text, loading }) => useSmoothStreamText(text, loading),
        { initialProps: { text: '', loading: true } },
      );

      // Empty loading content must NOT spin rAF frames.
      expect(rafSpy).not.toHaveBeenCalled();

      // Short text arrives -> starts rAF loop.
      rerender({ text: 'Hello', loading: true });
      expect(rafSpy).toHaveBeenCalledTimes(1);

      // Flush frames until caught up.
      let now = 100;
      while (queue.length > 0) {
        const cb = queue.shift()!;
        now += 50;
        act(() => {
          cb(now);
        });
      }
      expect(result.current).toBe('Hello');

      // Once caught up, no further rAF frame is scheduled while idle.
      const callsAtRest = rafSpy.mock.calls.length;
      expect(queue).toHaveLength(0);

      // Subsequent chunk wakes the loop again.
      rerender({ text: 'Hello world', loading: true });
      expect(rafSpy.mock.calls.length).toBe(callsAtRest + 1);

      // Toggling loading false -> true with unchanged text must keep full text
      // immediately (before any animation frame runs).
      rerender({ text: 'Hello world', loading: false });
      expect(result.current).toBe('Hello world');
      rerender({ text: 'Hello world', loading: true });
      expect(result.current).toBe('Hello world');
      while (queue.length > 0) {
        const cb = queue.shift()!;
        act(() => {
          cb(now + 50);
        });
      }
      expect(result.current).toBe('Hello world');
    } finally {
      rafSpy.mockRestore();
      cancelSpy.mockRestore();
    }
  });

  it('clamps displayedLen when streaming content resets and grows without flashing or rewinding', () => {
    const queue: FrameRequestCallback[] = [];
    const rafSpy = jest
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((cb) => {
        queue.push(cb);
        return queue.length;
      });
    const cancelSpy = jest
      .spyOn(window, 'cancelAnimationFrame')
      .mockImplementation(() => {});

    try {
      const { result, rerender } = renderHook(
        ({ text, loading }) => useSmoothStreamText(text, loading),
        { initialProps: { text: 'Intermediate answer text', loading: true } },
      );

      let now = 100;
      while (queue.length > 0) {
        const cb = queue.shift()!;
        now += 50;
        act(() => {
          cb(now);
        });
      }
      expect(result.current).toBe('Intermediate answer text');

      // TurnStream.closeAnswer() clears content before the final answer streams.
      rerender({ text: '', loading: true });
      expect(result.current).toBe('');

      // Next chunk arrives immediately (before any rAF runs): must start from 0,
      // never flash the full chunk and then rewind on the next rAF tick.
      rerender({ text: 'Final answer', loading: true });
      expect(result.current).toBe('');

      let prevLen = 0;
      while (queue.length > 0) {
        const cb = queue.shift()!;
        now += 32;
        act(() => {
          cb(now);
        });
        expect(result.current.length).toBeGreaterThanOrEqual(prevLen);
        prevLen = result.current.length;
      }
      expect(result.current).toBe('Final answer');
    } finally {
      rafSpy.mockRestore();
      cancelSpy.mockRestore();
    }
  });
});
