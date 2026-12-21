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

import { memo, useEffect, useState } from 'react';

const ActiveFadeTailWindow = 14;
const SettleDelayMs = 240;

interface StreamingTextProps {
  text: string;
  streaming: boolean;
}

/**
 * Gives newly streamed characters a soft fade-in reveal (Claude / Gemini feel)
 * without re-animating settled text or accumulating per-character DOM nodes:
 * - Only characters after the settled cursor inside the active trailing window
 *   render as keyed fade spans (`motion-safe:animate-chat-char-in`).
 * - Once characters finish fading in (or streaming stops), they merge invisibly
 *   back into plain text.
 */
export const StreamingText = memo(function StreamingText({
  text,
  streaming,
}: StreamingTextProps) {
  const [settledLen, setSettledLen] = useState<number>(() =>
    streaming ? Math.max(0, text.length - ActiveFadeTailWindow) : text.length,
  );

  useEffect(() => {
    if (!streaming) return;

    const timer = window.setTimeout(() => {
      setSettledLen(text.length);
    }, SettleDelayMs);

    return () => {
      window.clearTimeout(timer);
    };
  }, [streaming, text]);

  if (!streaming) {
    return <>{text}</>;
  }

  let effectiveSettled = Math.min(
    text.length,
    Math.max(settledLen, text.length - ActiveFadeTailWindow),
  );
  // Never slice between a UTF-16 high/low surrogate pair (e.g. emoji).
  if (effectiveSettled > 0 && effectiveSettled < text.length) {
    const code = text.charCodeAt(effectiveSettled);
    if (code >= 0xdc00 && code <= 0xdfff) {
      effectiveSettled -= 1;
    }
  }
  if (effectiveSettled >= text.length) {
    return <>{text}</>;
  }

  const prefix = text.slice(0, effectiveSettled);
  const tailChars = Array.from(text.slice(effectiveSettled));

  return (
    <>
      {prefix}
      {tailChars.map((char, offset) => (
        <span
          key={effectiveSettled + offset}
          className="motion-safe:animate-chat-char-in"
        >
          {char}
        </span>
      ))}
    </>
  );
});
