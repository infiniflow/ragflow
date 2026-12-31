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
  useCallback,
  useEffect,
  useMemo,
  useState,
  useSyncExternalStore,
} from 'react';

const BaseCharsPerSecond = 85;
const CatchupTimeMs = 155;
// Animate short initial chunks (e.g. first SSE flush after thinking/tool steps)
// from character 0, while avoiding replaying long transcripts when switching
// back into an already-streaming conversation.
const InitialChunkAnimateMaxLen = 120;
const FinishDurationMs = 144;
// Flush a few trailing characters immediately instead of delaying a finished reply.
const FinishThreshold = 6;

/**
 * Advances `cursor` by at least `step` characters without splitting surrogate
 * pairs, citation markers (`[1]`, `[ID:12]`), inline HTML tags, or repeated
 * markdown emphasis markers (`**`).
 */
export function advanceStreamCursor(
  text: string,
  cursor: number,
  step: number,
): number {
  const target = Math.min(text.length, cursor + Math.max(1, step));
  if (target >= text.length) return text.length;

  let next = target;

  // Avoid splitting a UTF-16 surrogate pair (e.g. emoji).
  const prevCode = text.charCodeAt(next - 1);
  if (prevCode >= 0xd800 && prevCode <= 0xdbff && next < text.length) {
    next += 1;
  }

  // Avoid stopping inside a citation marker like `[ID:12]` or `[12]`.
  const lookbackStart = Math.max(cursor, next - 12);
  const recent = text.slice(lookbackStart, next);
  const openBracket = recent.lastIndexOf('[');
  if (openBracket !== -1 && !recent.slice(openBracket).includes(']')) {
    const closeBracket = text.indexOf(']', next);
    if (
      closeBracket !== -1 &&
      closeBracket - (lookbackStart + openBracket) <= 24
    ) {
      next = closeBracket + 1;
    }
  }

  // Avoid stopping inside an HTML-like tag such as `<think>` or `</think>`.
  const recentForTag = text.slice(lookbackStart, next);
  const openAngle = recentForTag.lastIndexOf('<');
  if (openAngle !== -1 && !recentForTag.slice(openAngle).includes('>')) {
    const closeAngle = text.indexOf('>', next);
    if (closeAngle !== -1 && closeAngle - (lookbackStart + openAngle) <= 24) {
      next = closeAngle + 1;
    }
  }

  // Avoid splitting a `**` bold delimiter across two frames.
  if (next < text.length && text[next - 1] === '*' && text[next] === '*') {
    next += 1;
  }

  return Math.min(text.length, next);
}

function useStreamMotion(active: boolean) {
  const media = useMemo(
    () =>
      active
        ? globalThis.matchMedia?.('(prefers-reduced-motion: reduce)')
        : undefined,
    [active],
  );
  const subscribe = useCallback(
    (notify: () => void) => {
      media?.addEventListener('change', notify);
      return () => media?.removeEventListener('change', notify);
    },
    [media],
  );
  const reduced = useSyncExternalStore(
    subscribe,
    () => media?.matches ?? false,
    () => false,
  );
  return !reduced && typeof requestAnimationFrame !== 'undefined';
}

function streamProgress(
  loading: boolean,
  last: number,
  now: number,
  finishBy: number,
) {
  const dt = Math.min(64, Math.max(0, now - last));
  const fraction = loading
    ? 1 - Math.exp(-dt / CatchupTimeMs)
    : now >= finishBy
      ? 1
      : dt / (finishBy - last);
  return { dt, fraction };
}

// Pace short initial chunks and appends, leaving restored transcripts intact.
export function useSmoothStreamText(content: string, loading: boolean) {
  const [frame, setFrame] = useState(() => ({
    source: content,
    cursor:
      loading && content.length <= InitialChunkAnimateMaxLen
        ? 0
        : content.length,
    carry: 0,
    live: loading,
  }));

  const canAnimate = useStreamMotion(loading || frame.live);

  // A final snapshot can replace the draft. Its text boundaries need not
  // match the old cursor, even when the new answer is longer.
  const pending =
    canAnimate &&
    frame.live &&
    content.startsWith(frame.source) &&
    content.length - frame.cursor > (loading ? 0 : FinishThreshold);
  if (
    frame.source !== content ||
    (!pending && (frame.live !== loading || frame.cursor !== content.length))
  ) {
    setFrame(
      pending
        ? { ...frame, source: content }
        : { source: content, cursor: content.length, carry: 0, live: loading },
    );
  }

  useEffect(() => {
    if (!pending) return;
    let last = performance.now();
    const finishBy = last + FinishDurationMs;
    let id: number;
    const tick = (now: number) => {
      const { dt, fraction } = streamProgress(loading, last, now, finishBy);
      last = now;
      setFrame((prev) => {
        const { source, cursor, carry } = prev;
        const distance =
          carry +
          Math.max(
            (BaseCharsPerSecond * dt) / 1000,
            (source.length - cursor) * fraction,
          );
        const step = Math.floor(distance);
        return {
          ...prev,
          cursor: step ? advanceStreamCursor(source, cursor, step) : cursor,
          carry: distance - step,
        };
      });
      id = requestAnimationFrame(tick);
    };
    id = requestAnimationFrame(tick);
    return () => cancelAnimationFrame(id);
  }, [loading, pending]);

  const active = loading || pending;
  return {
    text: pending ? content.slice(0, frame.cursor) : content,
    active,
    revealing: active && canAnimate,
  };
}
