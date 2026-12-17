import type { IMessage, TurnBlock } from '@/interfaces/database/chat';
import { cn } from '@/lib/utils';
import { useEffect, useId, useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';

interface ChatWorkingBarProps {
  item: IMessage;
  loading: boolean;
}

const LivePhases = new Set([
  'starting',
  'running',
  'waiting_input',
  'stopping',
]);

const ToolActionKeys: Record<string, string> = {
  search_semantic_chunks: 'chat.turn.toolSemanticSearch',
  search_bm25_chunks: 'chat.turn.toolKeywordSearch',
  grep_chunks: 'chat.turn.toolGrepChunks',
  list_chunks: 'chat.turn.toolListChunks',
  web_search: 'chat.turn.toolWebSearch',
};

function RagflowBreathingLogo({
  isWaitingInput,
}: {
  isWaitingInput?: boolean;
}) {
  const gradId = useId();

  return (
    <svg
      width="16"
      height="16"
      viewBox="0 0 21 21"
      fill="none"
      aria-hidden="true"
      data-testid="chat-working-logo"
      className={cn(
        'size-4 shrink-0 motion-safe:animate-chat-logo-breathe',
        isWaitingInput && 'hue-rotate-180 saturate-150',
      )}
    >
      <path
        d="M2.25116 12.9625C2.72247 13.4334 2.72246 14.1968 2.25114 14.6676L2.22701 14.6917C1.75569 15.1626 0.991534 15.1626 0.520226 14.6917C0.0489157 14.2208 0.048923 13.4575 0.520242 12.9866L0.54438 12.9625C1.0157 12.4916 1.77985 12.4917 2.25116 12.9625Z"
        fillRule="evenodd"
        clipRule="evenodd"
        fill={`url(#${gradId})`}
      />
      <path
        d="M8.01036 13.2954C8.4858 13.7714 8.48442 14.5417 8.00721 15.0159L4.62883 18.3737C4.15167 18.848 3.37944 18.8466 2.90401 18.3706C2.42857 17.8947 2.42997 17.1243 2.90712 16.6501L6.28552 13.2923C6.7627 12.818 7.53492 12.8194 8.01036 13.2954Z"
        fillRule="evenodd"
        clipRule="evenodd"
        fill={`url(#${gradId})`}
      />
      <path
        d="M12.615 19.0513C12.9858 18.4906 13.7371 18.3391 14.2933 18.7129L14.3659 18.7617C14.922 19.1355 15.0723 19.8931 14.7015 20.4539C14.3308 21.0146 13.5794 21.1662 13.0233 20.7923L12.9507 20.7435C12.3945 20.3697 12.2443 19.6121 12.615 19.0513Z"
        fillRule="evenodd"
        clipRule="evenodd"
        fill={`url(#${gradId})`}
      />
      <path
        d="M20.6416 12.8694C21.1181 13.3412 21.1181 14.1062 20.6416 14.5779L18.9821 16.2209C18.5055 16.6927 17.7329 16.6927 17.2563 16.2209C16.7798 15.7492 16.7798 14.9842 17.2563 14.5124L18.9159 12.8694C19.3924 12.3977 20.1651 12.3977 20.6416 12.8694Z"
        fillRule="evenodd"
        clipRule="evenodd"
        fill={`url(#${gradId})`}
      />
      <path
        d="M20.6423 6.74578C21.1181 7.21939 21.1181 7.98723 20.6423 8.46078L8.39646 20.6483C7.92062 21.1219 7.14913 21.1219 6.67329 20.6483C6.19744 20.1747 6.19744 19.4069 6.67329 18.9333L18.9191 6.74578C19.3949 6.27224 20.1664 6.27224 20.6423 6.74578Z"
        fillRule="evenodd"
        clipRule="evenodd"
        fill={`url(#${gradId})`}
      />
      <path
        d="M18.3712 3.00296C18.8469 3.47567 18.8469 4.24207 18.3712 4.71477L11.3323 11.7111C10.8567 12.1838 10.0857 12.1838 9.6101 11.7111C9.13452 11.2383 9.13452 10.472 9.6101 9.99925L16.649 3.00296C17.1246 2.53026 17.8956 2.53026 18.3712 3.00296Z"
        fillRule="evenodd"
        clipRule="evenodd"
        fill={`url(#${gradId})`}
      />
      <path
        d="M14.657 0.674056C15.1346 1.14616 15.1351 1.9121 14.6582 2.38484L5.57783 11.3851C5.10089 11.8578 4.32708 11.8583 3.8495 11.3862C3.37191 10.9141 3.37139 10.1482 3.84834 9.67544L12.9286 0.675201C13.4056 0.202465 14.1794 0.20195 14.657 0.674056Z"
        fillRule="evenodd"
        clipRule="evenodd"
        fill={`url(#${gradId})`}
      />
      <path
        d="M5.62844 3.54484C6.10355 4.02013 6.10223 4.78941 5.62547 5.26307L2.079 8.78648C1.60224 9.26015 0.830593 9.25886 0.355473 8.78353C-0.119647 8.30825 -0.118319 7.53896 0.358439 7.06529L3.90491 3.54188C4.38167 3.06822 5.15331 3.06954 5.62844 3.54484Z"
        fillRule="evenodd"
        clipRule="evenodd"
        fill={`url(#${gradId})`}
      />
      <path
        d="M7.81221 0C8.4854 0 9.03115 0.542316 9.03115 1.21129V1.33242C9.03115 2.0014 8.4854 2.54372 7.81221 2.54372C7.13901 2.54372 6.59326 2.0014 6.59326 1.33242V1.21129C6.59326 0.542316 7.13901 0 7.81221 0Z"
        fillRule="evenodd"
        clipRule="evenodd"
        fill={`url(#${gradId})`}
      />
      <defs>
        <linearGradient
          id={gradId}
          x1="10.5"
          y1="0"
          x2="10.5"
          y2="21"
          gradientUnits="userSpaceOnUse"
        >
          <stop offset="0.16" stopColor="#1453F2" />
          <stop offset="0.82" stopColor="#00BE9B" />
        </linearGradient>
      </defs>
    </svg>
  );
}

function getToolDisplayName(
  block: TurnBlock,
  t: (key: string, opts?: Record<string, unknown>) => string,
): string {
  if (block.stage === 'shell') {
    const command = block.args?.replace(/ …$/, '') || t('chat.turn.command');
    return t('chat.turn.commandRunning', { command });
  }
  const toolName = block.tool || block.stage || '';
  const i18nKey = ToolActionKeys[toolName];
  if (i18nKey) {
    return t(i18nKey);
  }
  return toolName
    ? t('chat.turn.runningTool', { tool: toolName })
    : t('chat.turn.running');
}

function deriveWorkingLabel(
  item: IMessage,
  t: (key: string, opts?: Record<string, unknown>) => string,
): { key: string; label: string; detail?: string; isWaitingInput?: boolean } {
  const phase = item.phase ?? item.status;

  if (phase === 'waiting_input') {
    return {
      key: 'waiting_input',
      label: t('chat.turn.waitingInput'),
      isWaitingInput: true,
    };
  }
  if (phase === 'stopping') {
    return { key: 'stopping', label: t('chat.turn.stopping') };
  }
  if (phase === 'starting') {
    return { key: 'starting', label: t('chat.turn.starting') };
  }

  const blocks = item.turn_view?.blocks ?? [];
  const activeTool = [...blocks]
    .reverse()
    .find((b) => b.kind === 'tool' && b.status === 'running');

  if (activeTool) {
    const detail =
      activeTool.stage === 'shell'
        ? undefined
        : activeTool.summary || activeTool.args;
    return {
      key: `tool:${activeTool.block_id}`,
      label: getToolDisplayName(activeTool, t),
      detail: detail ? detail.slice(0, 80) : undefined,
    };
  }

  if (item.content && item.content.trim().length > 0) {
    const lastThinkOpen = item.content.lastIndexOf('<think>');
    const lastThinkClose = item.content.lastIndexOf('</think>');
    if (lastThinkOpen > lastThinkClose) {
      return { key: 'thinking', label: t('chat.thinking') };
    }
    const lastRetOpen = item.content.lastIndexOf('<retrieving>');
    const lastRetClose = item.content.lastIndexOf('</retrieving>');
    if (lastRetOpen > lastRetClose) {
      return { key: 'retrieving', label: t('chat.searching') };
    }
    return { key: 'writing', label: t('chat.turn.writing') };
  }

  const lastBlock = blocks.at(-1);
  if (lastBlock?.kind === 'reasoning') {
    return { key: 'reasoning', label: t('chat.thinking') };
  }

  return { key: 'running', label: t('chat.turn.running') };
}

/**
 * Live status row anchored at the very bottom of the active assistant reply
 * (below all process blocks and streamed markdown), pairing a breathing
 * RAGFlow logo with shimmer status text and a live elapsed timer.
 */
export function ChatWorkingBar({ item, loading }: ChatWorkingBarProps) {
  const { t } = useTranslation();
  const phase = item.phase ?? item.status;
  const isLive = loading || (Boolean(phase) && LivePhases.has(phase as string));

  const [elapsedMs, setElapsedMs] = useState(0);

  useEffect(() => {
    if (!isLive) {
      return;
    }

    const startedAt = Date.now() - (item.turn_view?.elapsed_ms ?? 0);
    const timer = window.setInterval(() => {
      setElapsedMs(Date.now() - startedAt);
    }, 100);

    return () => {
      window.clearInterval(timer);
    };
  }, [isLive, item.turn_view?.elapsed_ms]);

  const status = useMemo(
    () => (isLive ? deriveWorkingLabel(item, t) : null),
    [isLive, item, t],
  );

  if (!isLive || !status) return null;

  const displayElapsedMs = Math.max(elapsedMs, item.turn_view?.elapsed_ms ?? 0);
  const secondsText = `${(displayElapsedMs / 1000).toFixed(1)}s`;

  return (
    <div
      role="status"
      aria-live="polite"
      data-testid="chat-working-bar"
      className="mt-1.5 flex min-w-0 items-center gap-2 py-1 text-xs select-none"
    >
      <RagflowBreathingLogo isWaitingInput={status.isWaitingInput} />

      <span
        key={status.key}
        className={cn(
          'min-w-0 truncate font-medium motion-safe:animate-chat-status-in',
          'bg-gradient-to-r from-text-secondary via-text-primary to-text-secondary bg-[length:200%_100%] bg-clip-text text-transparent motion-safe:animate-chat-shimmer',
        )}
      >
        {status.label}
      </span>

      {status.detail && (
        <span className="hidden min-w-0 flex-1 truncate text-text-disabled sm:inline">
          {status.detail}
        </span>
      )}

      {displayElapsedMs >= 100 && (
        <span className="ml-auto shrink-0 tabular-nums text-text-disabled">
          {secondsText}
        </span>
      )}
    </div>
  );
}
