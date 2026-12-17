import { ChatCollapsible } from '@/components/chat-collapsible';
import { cn } from '@/lib/utils';
import { Brain, Search } from 'lucide-react';
import { memo, useCallback, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';

export type ContentSegment =
  | { kind: 'markdown'; text: string }
  | { kind: 'think' | 'retrieving'; text: string; closed: boolean };

const ReasoningTagReg = /<(think|retrieving)>([\s\S]*?)(<\/\1>|$)/gi;

/**
 * Splits legacy `<think>` and `<retrieving>` blocks out of a streamed answer so
 * they render with smooth auto-collapsing disclosures instead of static native
 * `<details>` elements. Preserves markdown outside those tags untouched.
 */
export function splitReasoningSegments(content: string): ContentSegment[] {
  if (!content || !/<(?:think|retrieving)>/i.test(content)) {
    return [{ kind: 'markdown', text: content }];
  }

  const segments: ContentSegment[] = [];
  let lastIndex = 0;

  ReasoningTagReg.lastIndex = 0;
  let match: RegExpExecArray | null;
  while ((match = ReasoningTagReg.exec(content)) !== null) {
    if (match.index > lastIndex) {
      const before = content.slice(lastIndex, match.index);
      if (before.trim().length > 0) {
        segments.push({ kind: 'markdown', text: before });
      }
    }

    const kind = match[1].toLowerCase() as 'think' | 'retrieving';
    const body = match[2];
    const closed = Boolean(match[3]);

    if (body.trim().length > 0 || !closed) {
      segments.push({ kind, text: body, closed });
    }
    lastIndex = ReasoningTagReg.lastIndex;
  }

  if (lastIndex < content.length) {
    const tail = content.slice(lastIndex);
    if (tail.trim().length > 0) {
      segments.push({ kind: 'markdown', text: tail });
    }
  }

  return segments.length > 0 ? segments : [{ kind: 'markdown', text: '' }];
}

interface ReasoningSegmentProps {
  kind: 'think' | 'retrieving';
  text: string;
  closed: boolean;
  loading: boolean;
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
          'whitespace-pre-wrap break-words',
          isLiveSegment && 'max-h-28 overflow-y-auto pr-1 scrollbar-auto',
        )}
      >
        {text.trim()}
      </div>
    </ChatCollapsible>
  );
});
