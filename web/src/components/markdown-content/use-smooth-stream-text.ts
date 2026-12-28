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

import { useEffect, useRef, useState } from 'react';

const BaseCharsPerSecond = 85;
const CatchupDivisor = 7;
// Animate short initial chunks (e.g. first SSE flush after thinking/tool steps)
// from character 0, while avoiding replaying long transcripts when switching
// back into an already-streaming conversation.
const InitialChunkAnimateMaxLen = 120;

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

/**
 * Smooths bursty SSE text updates into a fluid 60fps character-by-character
 * reveal (Claude / Gemini style) with adaptive catch-up speed.
 *
 * - Historical messages (`loading === false`) render immediately with zero lag.
 * - Mounting mid-stream starts from the existing text length rather than
 *   replaying already-received text from character 0.
 */
export function useSmoothStreamText(content: string, loading: boolean): string {
  const initialLen =
    loading &&
    typeof requestAnimationFrame !== 'undefined' &&
    content.length > 0 &&
    content.length <= InitialChunkAnimateMaxLen
      ? 0
      : content.length;
  const [displayedLen, setDisplayedLen] = useState<number>(initialLen);
  if (
    (!loading && displayedLen !== content.length) ||
    (loading && content.length < displayedLen)
  ) {
    setDisplayedLen(content.length);
  }
  const displayedLenRef = useRef<number>(initialLen);
  const cursorRef = useRef<number>(initialLen);
  const targetRef = useRef<string>(content);
  const lastFrameRef = useRef<number>(0);
  const rafIdRef = useRef<number | null>(null);

  useEffect(() => {
    displayedLenRef.current = displayedLen;
  }, [displayedLen]);

  useEffect(() => {
    targetRef.current = content;

    const stopLoop = () => {
      if (rafIdRef.current !== null) {
        cancelAnimationFrame(rafIdRef.current);
        rafIdRef.current = null;
      }
    };

    if (!loading || typeof requestAnimationFrame === 'undefined') {
      stopLoop();
      cursorRef.current = content.length;
      return;
    }

    if (content.length < cursorRef.current) {
      stopLoop();
      cursorRef.current = content.length;
    }

    // Demand-driven rAF: stay idle (zero frames) while caught up, and spin up
    // only when unrevealed characters arrive (or to heal stale displayedLen
    // after a loading false -> true transition).
    if (cursorRef.current >= content.length) {
      if (
        displayedLenRef.current < content.length &&
        rafIdRef.current === null
      ) {
        rafIdRef.current = requestAnimationFrame(() => {
          rafIdRef.current = null;
          setDisplayedLen(targetRef.current.length);
        });
      }
      return;
    }
    if (rafIdRef.current !== null) {
      return;
    }

    lastFrameRef.current = performance.now();

    const tick = (now: number) => {
      rafIdRef.current = null;
      const target = targetRef.current;
      const current = Math.min(cursorRef.current, target.length);

      if (current >= target.length) {
        return;
      }

      const dt = Math.min(64, Math.max(8, now - lastFrameRef.current));
      lastFrameRef.current = now;

      const backlog = target.length - current;
      const baseStep = Math.max(
        1,
        Math.round((BaseCharsPerSecond * dt) / 1000),
      );
      const adaptiveStep = Math.max(
        baseStep,
        Math.ceil(backlog / CatchupDivisor),
      );
      const next = advanceStreamCursor(target, current, adaptiveStep);

      cursorRef.current = next;
      setDisplayedLen(next);

      if (next < targetRef.current.length) {
        rafIdRef.current = requestAnimationFrame(tick);
      }
    };

    rafIdRef.current = requestAnimationFrame(tick);
  }, [content, loading]);

  useEffect(() => {
    return () => {
      if (rafIdRef.current !== null) {
        cancelAnimationFrame(rafIdRef.current);
        rafIdRef.current = null;
      }
    };
  }, []);

  if (!loading || displayedLen >= content.length) {
    return content;
  }

  return content.slice(0, displayedLen);
}
