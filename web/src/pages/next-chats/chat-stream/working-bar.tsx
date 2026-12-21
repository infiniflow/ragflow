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

import { splitReasoningSegments } from '@/components/markdown-content/reasoning-segment';
import { MessageType } from '@/constants/chat';
import type { IMessage, TurnBlock } from '@/interfaces/database/chat';
import { cn } from '@/lib/utils';
import { useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import {
  clearTurnStartTime,
  getOrSeedTurnStart,
  isLiveTurnPhase,
  setTurnStartTime,
  ToolLabelKeys,
} from './utils';

interface ChatWorkingBarProps {
  item: IMessage;
  loading: boolean;
}

function RagflowBreathingLogo({
  isWaitingInput,
}: {
  isWaitingInput?: boolean;
}) {
  return (
    <img
      src="/logo.svg"
      alt=""
      aria-hidden="true"
      data-testid="chat-working-logo"
      className={cn(
        'size-4 shrink-0 motion-safe:animate-chat-logo-breathe',
        isWaitingInput && 'hue-rotate-180 saturate-150',
      )}
    />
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
  const i18nKey = ToolLabelKeys[toolName];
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

  if (
    item.role === MessageType.Assistant &&
    item.content &&
    item.content.trim().length > 0
  ) {
    const segments = splitReasoningSegments(item.content);
    const trailingSegment = segments.at(-1);
    if (
      trailingSegment &&
      trailingSegment.kind !== 'markdown' &&
      !trailingSegment.closed
    ) {
      return trailingSegment.kind === 'retrieving'
        ? { key: 'retrieving', label: t('chat.searching') }
        : { key: 'thinking', label: t('chat.thinking') };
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
  const isLive = loading || isLiveTurnPhase(phase);
  // Prefer immutable clientKey so the first SSE frame adding `turn_id` does
  // not change the timer key and reset the elapsed baseline to 0.
  const turnKey = item.clientKey ?? item.turn_id ?? item.id;

  const serverElapsedMs = item.turn_view?.elapsed_ms ?? 0;
  const serverElapsedRef = useRef(serverElapsedMs);
  useEffect(() => {
    serverElapsedRef.current = serverElapsedMs;
  }, [serverElapsedMs]);

  const [elapsedMs, setElapsedMs] = useState(0);

  useEffect(() => {
    if (!isLive) {
      clearTurnStartTime(turnKey);
      return;
    }

    let startedAt = getOrSeedTurnStart(turnKey, serverElapsedRef.current);
    const timer = window.setInterval(() => {
      const now = Date.now();
      const localElapsed = now - startedAt;
      if (serverElapsedRef.current > localElapsed) {
        startedAt = now - serverElapsedRef.current;
        setTurnStartTime(turnKey, startedAt);
        setElapsedMs(serverElapsedRef.current);
      } else {
        setElapsedMs(localElapsed);
      }
    }, 100);

    return () => {
      window.clearInterval(timer);
    };
  }, [isLive, turnKey]);

  const status = useMemo(
    () => (isLive ? deriveWorkingLabel(item, t) : null),
    [isLive, item, t],
  );

  if (!isLive || !status) return null;

  const displayElapsedMs = Math.max(elapsedMs, serverElapsedMs);
  const secondsText = `${(displayElapsedMs / 1000).toFixed(1)}s`;

  return (
    <div
      data-testid="chat-working-bar"
      className="mt-1.5 flex min-w-0 items-center gap-2 py-1 text-xs select-none motion-safe:animate-chat-status-in"
    >
      <RagflowBreathingLogo isWaitingInput={status.isWaitingInput} />

      <span
        key={status.key}
        role="status"
        aria-live="polite"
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
        <span
          aria-hidden="true"
          className="ml-auto shrink-0 tabular-nums text-text-disabled"
        >
          {secondsText}
        </span>
      )}
    </div>
  );
}
