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

import { ChatCollapsible } from '@/components/chat-collapsible';
import { cn } from '@/lib/utils';
import { Brain, Search } from 'lucide-react';
import {
  memo,
  ReactNode,
  useCallback,
  useEffect,
  useRef,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';

export type ContentSegment =
  | { kind: 'markdown'; text: string }
  | { kind: 'think' | 'retrieving'; text: string; closed: boolean };

const OpenReasoningTagReg = /^<(think|retrieving)>/i;
const FenceLineStartReg = /^ {0,3}(`{3,}|~{3,})([^\r]*)\r?$/;
const IndentedCodeLineReg = /^(?: {4}|\t)/;

function isEscaped(content: string, index: number): boolean {
  let backslashes = 0;
  for (let j = index - 1; j >= 0 && content[j] === '\\'; j--) backslashes++;
  return backslashes % 2 === 1;
}

/**
 * Finds the end index of the next backtick run whose exact length equals
 * `tickLen` within the same inline paragraph (stopping at blank lines), or -1
 * if none exists.
 */
function findClosingBacktickRun(
  content: string,
  from: number,
  tickLen: number,
): number {
  const len = content.length;
  let pos = from;
  while (pos < len) {
    if (content[pos] === '\n') {
      // Inline code spans cannot cross a blank-line paragraph boundary.
      let next = pos + 1;
      while (next < len && (content[next] === ' ' || content[next] === '\t')) {
        next++;
      }
      if (next < len && content[next] === '\n') {
        return -1;
      }
      pos++;
      continue;
    }
    if (content[pos] === '`') {
      let runEnd = pos;
      while (runEnd < len && content[runEnd] === '`') runEnd++;
      if (runEnd - pos === tickLen) {
        return runEnd;
      }
      pos = runEnd;
      continue;
    }
    pos++;
  }
  return -1;
}

/**
 * Splits legacy `<think>` and `<retrieving>` blocks out of a streamed answer so
 * they render with smooth auto-collapsing disclosures instead of static native
 * `<details>` elements. Ignores literal tags inside fenced code blocks,
 * indented code blocks, and inline backtick code spans while preserving
 * support for unclosed streams.
 */
export function splitReasoningSegments(content: string): ContentSegment[] {
  if (!content || !/<(?:think|retrieving)>/i.test(content)) {
    return [{ kind: 'markdown', text: content }];
  }

  const segments: ContentSegment[] = [];
  let mdStart = 0;
  let i = 0;
  const len = content.length;
  let prevLineBlank = true;
  let inIndentedCode = false;

  const flushMarkdown = (end: number) => {
    if (end > mdStart) {
      const slice = content.slice(mdStart, end);
      if (slice.trim().length > 0) {
        segments.push({ kind: 'markdown', text: slice });
      }
    }
  };

  while (i < len) {
    // At line starts, handle fenced code blocks and CommonMark indented code blocks.
    if (i === 0 || content[i - 1] === '\n') {
      const lineEnd = content.indexOf('\n', i);
      const nextLineStart = lineEnd === -1 ? len : lineEnd + 1;
      const line = content.slice(i, lineEnd === -1 ? len : lineEnd);

      if (line.trim().length === 0) {
        prevLineBlank = true;
        i = nextLineStart;
        continue;
      }

      if ((prevLineBlank || inIndentedCode) && IndentedCodeLineReg.test(line)) {
        inIndentedCode = true;
        prevLineBlank = false;
        i = nextLineStart;
        continue;
      }

      inIndentedCode = false;
      prevLineBlank = false;

      const fenceMatch = FenceLineStartReg.exec(line);
      if (
        fenceMatch &&
        (fenceMatch[1][0] !== '`' || !fenceMatch[2].includes('`'))
      ) {
        const fenceChar = fenceMatch[1][0];
        const fenceLen = fenceMatch[1].length;
        const closeReg = new RegExp(`^ {0,3}${fenceChar}{${fenceLen},}\\s*$`);
        let pos = nextLineStart;
        while (pos < len) {
          const nextEnd = content.indexOf('\n', pos);
          const nextLine = content.slice(pos, nextEnd === -1 ? len : nextEnd);
          pos = nextEnd === -1 ? len : nextEnd + 1;
          if (closeReg.test(nextLine)) {
            break;
          }
        }
        i = pos;
        continue;
      }
    }

    // Skip inline code spans (`...`), matching complete unescaped backtick runs.
    if (content[i] === '`') {
      if (isEscaped(content, i)) {
        i++;
        continue;
      }
      let tickEnd = i;
      while (tickEnd < len && content[tickEnd] === '`') tickEnd++;
      const tickLen = tickEnd - i;
      const closedEnd = findClosingBacktickRun(content, tickEnd, tickLen);
      i = closedEnd === -1 ? tickEnd : closedEnd;
      continue;
    }

    if (content[i] === '<') {
      if (content.startsWith('<!--', i)) {
        const commentEnd = content.indexOf('-->', i + 4);
        i = commentEnd === -1 ? len : commentEnd + 3;
        continue;
      }

      const openMatch = OpenReasoningTagReg.exec(content.slice(i));
      if (openMatch) {
        flushMarkdown(i);
        const kind = openMatch[1].toLowerCase() as 'think' | 'retrieving';
        const bodyStart = i + openMatch[0].length;
        // Match closing tag directly on `content` (not `toLowerCase()`) so
        // Unicode case mappings that change UTF-16 length (e.g. `İ`) cannot
        // shift offsets.
        const closeReg = kind === 'think' ? /<\/think>/gi : /<\/retrieving>/gi;
        closeReg.lastIndex = bodyStart;
        const closeMatch = closeReg.exec(content);
        const closed = closeMatch !== null;
        const body = closed
          ? content.slice(bodyStart, closeMatch.index)
          : content.slice(bodyStart);

        if (body.trim().length > 0 || !closed) {
          segments.push({ kind, text: body, closed });
        }

        i = closed ? closeMatch.index + closeMatch[0].length : len;
        mdStart = i;
        prevLineBlank = i === 0 || content[i - 1] === '\n';
        inIndentedCode = false;
        continue;
      }
    }

    i++;
  }

  flushMarkdown(len);

  return segments.length > 0 ? segments : [{ kind: 'markdown', text: '' }];
}

interface ReasoningSegmentProps {
  kind: 'think' | 'retrieving';
  text: string;
  closed: boolean;
  loading: boolean;
  /** Optional sanitized, citation-aware renderer used when a completed disclosure is expanded. */
  renderCompletedBody?: (body: string) => ReactNode;
}

/**
 * Auto-collapsing reasoning/retrieval disclosure for non-structured streams:
 * - While unclosed & streaming: shows a compact scrollable live preview.
 * - As soon as `</think>` closes (or streaming finishes): smoothly collapses
 *   unless the user manually pinned it open.
 */
export const ReasoningSegment = memo(function ReasoningSegment({
  kind,
  text,
  closed,
  loading,
  renderCompletedBody,
}: ReasoningSegmentProps) {
  const { t } = useTranslation();
  const [userPinned, setUserPinned] = useState<boolean | undefined>(undefined);
  const previewRef = useRef<HTMLDivElement>(null);

  const isLiveSegment = loading && !closed;
  const open = userPinned ?? isLiveSegment;

  const handleToggle = useCallback((nextOpen: boolean) => {
    setUserPinned(nextOpen);
  }, []);

  // Keep the compact live preview scrolled to the newest reasoning line.
  useEffect(() => {
    if (isLiveSegment && open && previewRef.current) {
      previewRef.current.scrollTop = previewRef.current.scrollHeight;
    }
  }, [isLiveSegment, open, text]);

  const Icon = kind === 'retrieving' ? Search : Brain;
  const label =
    kind === 'retrieving'
      ? isLiveSegment
        ? t('chat.searching')
        : t('chat.turn.retrieved')
      : isLiveSegment
        ? t('chat.thinking')
        : t('chat.thought');

  return (
    <ChatCollapsible
      open={open}
      onToggle={handleToggle}
      animateOnMount={isLiveSegment}
      className="mb-2"
      testId={`reasoning-segment-${kind}`}
      trigger={
        <span className="inline-flex min-w-0 items-center gap-1.5 font-medium">
          <Icon
            size={13}
            className={cn(
              'shrink-0',
              isLiveSegment
                ? 'text-accent-primary motion-safe:animate-pulse'
                : 'text-text-disabled',
            )}
          />
          <span
            className={cn(
              isLiveSegment &&
                'bg-gradient-to-r from-text-secondary via-text-primary to-text-secondary bg-[length:200%_100%] bg-clip-text text-transparent motion-safe:animate-chat-shimmer',
            )}
          >
            {label}
          </span>
        </span>
      }
      contentClassName="text-xs leading-relaxed text-text-secondary"
    >
      <div
        ref={previewRef}
        className={cn(
          !isLiveSegment && open && renderCompletedBody
            ? 'break-words'
            : 'whitespace-pre-wrap break-words',
          isLiveSegment && 'max-h-28 overflow-y-auto pr-1 scrollbar-auto',
        )}
      >
        {!isLiveSegment && open && renderCompletedBody
          ? renderCompletedBody(text.trim())
          : text.trim()}
      </div>
    </ChatCollapsible>
  );
});
