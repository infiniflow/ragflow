import {
  advanceStreamCursor,
  useSmoothStreamText,
} from '../use-smooth-stream-text';
import { renderHook } from '@testing-library/react';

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
});
