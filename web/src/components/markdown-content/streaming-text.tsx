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

  const effectiveSettled = Math.min(
    text.length,
    Math.max(settledLen, text.length - ActiveFadeTailWindow),
  );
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
