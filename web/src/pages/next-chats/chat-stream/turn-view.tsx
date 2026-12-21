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
import MarkdownContent from '@/components/markdown-content';
import { Button } from '@/components/ui/button';
import TurnQuestionCard from '@/ee/components/turn-question-card';
import type {
  IMessage,
  IReference,
  IReferenceChunk,
  TurnBlock,
  TurnView,
} from '@/interfaces/database/chat';
import { cn } from '@/lib/utils';
import { fetchTurnView } from '@/services/chat-completion-stream';
import {
  AlertCircle,
  Brain,
  Check,
  Clock3,
  CornerDownRight,
  FileSearch,
  Globe,
  ListTree,
  Search,
  Sparkles,
  Terminal,
  Wrench,
} from 'lucide-react';
import { memo, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useChatStreamStore } from './store';
import { isLiveTurnPhase, ToolLabelKeys } from './utils';

const CommandTitles: Record<string, string> = {
  running: 'chat.turn.commandRunning',
  completed: 'chat.turn.commandCompleted',
  failed: 'chat.turn.commandFailed',
  interrupted: 'chat.turn.commandStopped',
};

type Props = {
  item: IMessage;
  chatId: string;
  sessionId: string;
  userId: string;
  reference: IReference;
  clickDocumentButton?: (id: string, chunk: IReferenceChunk) => void;
  canSend: boolean;
};

function formatDuration(ms?: number): string {
  if (ms === undefined || ms < 0) return '';
  if (ms === 0) return '<1ms';
  if (ms < 1000) return `${Math.round(ms)}ms`;
  return `${(ms / 1000).toFixed(1)}s`;
}

function ToolStepIcon({ block }: { block: TurnBlock }) {
  const iconClass = 'shrink-0 text-text-disabled';
  if (block.stage === 'shell') {
    return <Terminal size={13} className={iconClass} />;
  }
  const tool = (block.tool || block.stage || '').toLowerCase();
  if (tool.includes('grep')) {
    return <FileSearch size={13} className={iconClass} />;
  }
  if (tool.includes('list')) {
    return <ListTree size={13} className={iconClass} />;
  }
  if (tool.includes('web') || tool.includes('internet')) {
    return <Globe size={13} className={iconClass} />;
  }
  if (tool.includes('search') || tool.includes('retriev')) {
    return <Search size={13} className={iconClass} />;
  }
  return <Wrench size={13} className={iconClass} />;
}

function StepStatusIcon({
  status,
  label,
}: {
  status?: string;
  label?: string;
}) {
  if (status === 'running') {
    return (
      <span className="inline-flex items-center">
        <span
          className="size-1.5 shrink-0 rounded-full bg-accent-primary motion-safe:animate-pulse"
          aria-hidden="true"
        />
        {label && <span className="sr-only">{label}</span>}
      </span>
    );
  }
  if (status === 'failed') {
    return (
      <span className="inline-flex items-center">
        <AlertCircle
          size={12}
          className="shrink-0 text-state-error"
          aria-hidden="true"
        />
        {label && <span className="sr-only">{label}</span>}
      </span>
    );
  }
  if (status === 'interrupted') {
    return (
      <span className="inline-flex items-center gap-1 text-[11px] text-text-disabled">
        <AlertCircle size={12} className="shrink-0" aria-hidden="true" />
        {label && <span>{label}</span>}
      </span>
    );
  }
  if (status === 'completed') {
    return (
      <span className="inline-flex items-center">
        <Check
          size={12}
          className="shrink-0 text-state-success"
          aria-hidden="true"
        />
        {label && <span className="sr-only">{label}</span>}
      </span>
    );
  }
  return null;
}

const ProcessBlock = memo(function ProcessStep({
  block,
  sessionId,
  turnId,
  reference,
  clickDocumentButton,
  isLiveStep = false,
}: { block: TurnBlock; turnId: string; isLiveStep?: boolean } & Pick<
  Props,
  'sessionId' | 'reference' | 'clickDocumentButton'
>) {
  const { t } = useTranslation();
  const id = `${turnId}/${block.block_id}`;
  const userExpanded = useChatStreamStore(
    (s) => s.sessions[sessionId]?.expanded?.[id],
  );
  const handleToggle = useCallback(
    (nextOpen: boolean) => {
      const state = useChatStreamStore.getState();
      state.patchSession(sessionId, {
        expanded: { ...state.sessions[sessionId]?.expanded, [id]: nextOpen },
      });
    },
    [id, sessionId],
  );

  const duration = formatDuration(block.duration_ms);
  const reasoningPreviewRef = useRef<HTMLDivElement>(null);
  const isReasoningBlock =
    block.kind !== 'truncated' &&
    block.kind !== 'error' &&
    block.kind !== 'interaction' &&
    block.kind !== 'answer' &&
    block.kind !== 'tool';
  const reasoningOpen = userExpanded ?? isLiveStep;

  // Keep the compact live reasoning preview scrolled to the newest text line.
  useEffect(() => {
    if (
      isReasoningBlock &&
      isLiveStep &&
      reasoningOpen &&
      reasoningPreviewRef.current
    ) {
      reasoningPreviewRef.current.scrollTop =
        reasoningPreviewRef.current.scrollHeight;
    }

    if (!isReasoningBlock || !isLiveStep || !reasoningOpen) return;
    const preview = reasoningPreviewRef.current;
    if (!preview || typeof MutationObserver === 'undefined') return;

    const followRenderedGrowth = () => {
      preview.scrollTop = preview.scrollHeight;
    };
    const observer = new MutationObserver(followRenderedGrowth);
    observer.observe(preview, {
      childList: true,
      characterData: true,
      subtree: true,
    });
    return () => observer.disconnect();
  }, [isReasoningBlock, isLiveStep, reasoningOpen, block.text]);

  if (block.kind === 'truncated') {
    return (
      <p className="py-0.5 text-xs text-text-disabled">
        {t('chat.turn.truncated', {
          count: block.omitted_blocks ?? 0,
          bytes: block.omitted_bytes,
        })}
      </p>
    );
  }

  if (block.kind === 'error') {
    return (
      <p
        role="alert"
        className="my-1 rounded-lg border border-state-error/30 bg-state-error-5 px-3 py-2 text-xs text-state-error break-words"
      >
        {block.message}
      </p>
    );
  }

  if (block.kind === 'interaction') {
    const action = block.interaction;
    if (!action || action.kind === 'question') return null;
    return (
      <div className="my-1.5 flex min-w-0 flex-wrap items-start gap-x-2 gap-y-1 rounded-lg border border-border-default bg-bg-card px-3 py-2 text-xs">
        {action.kind === 'steer' && (
          <span className="inline-flex items-center gap-1 font-medium text-text-secondary">
            <CornerDownRight className="size-3.5" />
            {t('chat.turn.steer')}
          </span>
        )}
        <span className="min-w-0 flex-1 basis-48 whitespace-pre-wrap break-words text-text-primary">
          {action.summary}
        </span>
        <span
          role="status"
          className="inline-flex items-center gap-1 text-xs leading-5 text-text-secondary"
        >
          {action.status === 'accepted' && <Check className="size-3.5" />}
          {t(`chat.turn.${action.status}`, { defaultValue: action.status })}
        </span>
      </div>
    );
  }

  if (block.kind === 'answer') {
    return (
      <MarkdownContent
        structured
        loading={false}
        content={block.text ?? ''}
        reference={reference}
        clickDocumentButton={clickDocumentButton}
      />
    );
  }

  if (block.kind === 'tool') {
    const statusText = t(
      block.status === 'failed'
        ? 'chat.turn.toolFailed'
        : `chat.turn.${block.status}`,
      { defaultValue: block.status ?? '' },
    );

    if (block.stage === 'shell') {
      const command = block.args?.replace(/ …$/, '') || t('chat.turn.command');
      const titleKey = CommandTitles[block.status ?? ''];
      return (
        <ChatCollapsible
          open={userExpanded ?? isLiveStep}
          onToggle={handleToggle}
          animateOnMount={isLiveStep}
          triggerClassName="w-full py-1"
          testId={`process-step-${block.block_id}`}
          trigger={
            <span className="flex min-w-0 flex-1 items-center gap-2">
              <ToolStepIcon block={block} />
              <span
                className={cn(
                  'min-w-0 truncate font-mono text-xs',
                  block.status === 'failed'
                    ? 'text-state-error'
                    : 'text-text-secondary',
                )}
              >
                {titleKey ? t(titleKey, { command }) : command}
              </span>
              <span className="ml-auto flex shrink-0 items-center gap-1.5">
                <StepStatusIcon status={block.status} label={statusText} />
                {duration && (
                  <span className="tabular-nums text-[11px] text-text-disabled">
                    {duration}
                  </span>
                )}
              </span>
            </span>
          }
        >
          <div className="my-1 flex flex-col gap-1.5 rounded-lg border border-border-default bg-bg-card px-3 py-2">
            {block.args && (
              <code className="font-mono text-xs break-all text-text-primary">
                {block.args}
              </code>
            )}
            <div className="flex items-center gap-1.5 text-xs text-text-secondary">
              <StepStatusIcon status={block.status} />
              <span>{statusText}</span>
              {block.exit_code != null && (
                <span>
                  · {t('chat.turn.exitCode', { code: block.exit_code })}
                </span>
              )}
            </div>
          </div>
        </ChatCollapsible>
      );
    }

    const rawTool = block.tool || block.stage || '';
    const semanticLabel = ToolLabelKeys[rawTool]
      ? t(ToolLabelKeys[rawTool])
      : rawTool;
    const hasDetails = Boolean(block.args || block.summary);

    if (!hasDetails) {
      return (
        <div className="flex min-w-0 items-center gap-2 py-1 pl-5 text-xs text-text-secondary">
          <ToolStepIcon block={block} />
          <span className="min-w-0 truncate">{semanticLabel}</span>
          <span className="ml-auto flex shrink-0 items-center gap-1.5">
            <StepStatusIcon status={block.status} label={statusText} />
            {duration && (
              <span className="tabular-nums text-[11px] text-text-disabled">
                {duration}
              </span>
            )}
          </span>
        </div>
      );
    }

    return (
      <ChatCollapsible
        open={userExpanded ?? isLiveStep}
        onToggle={handleToggle}
        animateOnMount={isLiveStep}
        triggerClassName="w-full py-1"
        testId={`process-step-${block.block_id}`}
        trigger={
          <span className="flex min-w-0 flex-1 items-center gap-2">
            <ToolStepIcon block={block} />
            <span
              className="max-w-[55%] truncate font-medium text-text-secondary"
              title={semanticLabel}
            >
              {semanticLabel}
            </span>
            {block.summary && (
              <span className="min-w-0 flex-1 truncate text-text-disabled">
                {block.summary}
              </span>
            )}
            <span className="ml-auto flex shrink-0 items-center gap-1.5">
              <StepStatusIcon status={block.status} label={statusText} />
              {duration && (
                <span className="tabular-nums text-[11px] text-text-disabled">
                  {duration}
                </span>
              )}
            </span>
          </span>
        }
      >
        <div className="my-1 flex flex-col gap-1.5 rounded-lg border border-border-default bg-bg-card px-3 py-2 text-xs">
          {block.args && (
            <code className="block max-h-32 overflow-auto font-mono whitespace-pre-wrap break-all text-text-secondary">
              {block.args}
            </code>
          )}
          {block.summary && (
            <p className="m-0 whitespace-pre-wrap break-words text-text-primary">
              {block.summary}
            </p>
          )}
        </div>
      </ChatCollapsible>
    );
  }

  // Reasoning block: stays compactly previewed only while actively streaming
  // as the current step; auto-collapses once finished or superseded.
  return (
    <ChatCollapsible
      open={reasoningOpen}
      onToggle={handleToggle}
      animateOnMount={isLiveStep}
      triggerClassName="w-full py-1"
      testId={`process-step-${block.block_id}`}
      trigger={
        <span className="flex min-w-0 flex-1 items-center gap-2">
          <Brain size={13} className="shrink-0 text-text-disabled" />
          <span className="min-w-0 truncate">
            {t(
              isLiveStep && block.duration_ms === undefined
                ? 'chat.thinking'
                : 'chat.turn.reasoning',
            )}
          </span>
          {duration && (
            <span className="ml-auto shrink-0 tabular-nums text-[11px] text-text-disabled">
              {duration}
            </span>
          )}
        </span>
      }
    >
      <div
        ref={reasoningPreviewRef}
        className={cn(
          'text-xs leading-relaxed text-text-secondary',
          isLiveStep && 'max-h-28 overflow-y-auto pr-1 scrollbar-auto',
        )}
      >
        <MarkdownContent
          structured
          loading={isLiveStep}
          content={block.text ?? ''}
          reference={reference}
          clickDocumentButton={clickDocumentButton}
          hideLoadingDots
        />
      </div>
    </ChatCollapsible>
  );
});

export function ChatTurnView({
  item,
  chatId,
  sessionId,
  userId,
  reference,
  clickDocumentButton,
  canSend,
}: Props) {
  const { t } = useTranslation();
  const turnId = item.turn_id!;
  const [loaded, setLoaded] = useState<TurnView>();
  const [failed, setFailed] = useState(false);
  const [retry, setRetry] = useState(0);

  const phase = item.phase ?? item.status;
  const live = isLiveTurnPhase(phase);

  const view = item.turn_view ?? loaded;
  const blocks = useMemo(() => view?.blocks ?? [], [view?.blocks]);

  const activityBlocks = useMemo(
    () => blocks.filter((block) => block.kind !== 'error'),
    [blocks],
  );
  const errorBlocks = useMemo(
    () => blocks.filter((block) => block.kind === 'error'),
    [blocks],
  );
  const steerBlocks = useMemo(
    () => blocks.filter((block) => block.interaction?.kind === 'steer'),
    [blocks],
  );

  // Stay expanded while live and no answer text is currently streaming, then
  // auto-collapse once answer text begins streaming or the turn finishes. If a
  // follow-up tool round closes an intermediate answer (`TurnStream.closeAnswer`
  // clears `item.content` and moves it into an `answer` block), the panel
  // re-expands to surface the new tool step and archived intermediate answer.
  // Always honors the user's explicit expand/collapse choice.
  const isProcessActive = live && !item.content?.trim();

  const userOpen = useChatStreamStore(
    (s) => s.sessions[sessionId]?.expanded?.[turnId],
  );
  const open = userOpen ?? isProcessActive;

  const handleToggleTurn = useCallback(
    (nextOpen: boolean) => {
      const state = useChatStreamStore.getState();
      state.patchSession(sessionId, {
        expanded: {
          ...state.sessions[sessionId]?.expanded,
          [turnId]: nextOpen,
        },
      });
    },
    [sessionId, turnId],
  );

  useEffect(() => {
    if (
      !open ||
      !chatId ||
      !userId ||
      !item.has_turn_view ||
      item.turn_view ||
      loaded
    ) {
      return;
    }
    let active = true;
    void fetchTurnView(chatId, sessionId, turnId)
      .then((data) => {
        if (active && data?.version === 1 && data.turn_id === turnId) {
          setLoaded(data);
        }
      })
      .catch(() => {
        if (active) setFailed(true);
      });
    return () => {
      active = false;
    };
  }, [
    chatId,
    sessionId,
    userId,
    turnId,
    item.has_turn_view,
    item.turn_view,
    open,
    retry,
    loaded,
  ]);

  const retryLoad = useCallback(() => {
    setFailed(false);
    setRetry((value) => value + 1);
  }, []);

  const summaryLabel = useMemo(() => {
    const tools = activityBlocks.filter((b) => b.kind === 'tool');
    const commands = tools.filter((b) => b.stage === 'shell').length;
    const regularTools = tools.length - commands;
    const hasReasoning = activityBlocks.some((b) => b.kind === 'reasoning');
    const seconds = Math.round(
      (view?.elapsed_ms ?? item.elapsed_ms ?? 0) / 1000,
    );

    const parts: string[] = [];
    if (hasReasoning) parts.push(t('chat.turn.reasoning'));
    if (regularTools > 0)
      parts.push(t('chat.turn.tools', { count: regularTools }));
    if (commands > 0) parts.push(t('chat.turn.commands', { count: commands }));

    if (parts.length > 0) {
      if (!live && seconds > 0) {
        parts.push(`${seconds}s`);
      }
      return parts.join(' · ');
    }

    if (live) return t('chat.turn.process');
    return seconds > 0
      ? t('chat.turn.elapsed', { seconds })
      : t('chat.turn.process');
  }, [activityBlocks, item.elapsed_ms, live, t, view?.elapsed_ms]);

  const showActivityPanel =
    activityBlocks.length > 0 || (item.has_turn_view && !view);

  const problem =
    item.error_code === 'save_failed'
      ? 'unsaved'
      : item.incomplete
        ? 'unknown'
        : phase;

  const lastActivityIndex = activityBlocks.length - 1;

  return (
    <>
      {showActivityPanel && (
        <ChatCollapsible
          open={open}
          onToggle={handleToggleTurn}
          animateOnMount={isProcessActive}
          className="mb-1"
          testId="chat-turn-activity"
          trigger={
            <span className="inline-flex min-w-0 items-center gap-1.5 font-medium">
              {isProcessActive ? (
                <Sparkles
                  size={13}
                  className="shrink-0 text-accent-primary motion-safe:animate-pulse"
                />
              ) : (
                <Clock3 size={13} className="shrink-0 text-text-disabled" />
              )}
              <span className="truncate">{summaryLabel}</span>
            </span>
          }
          contentClassName="space-y-0.5 py-1"
        >
          {failed && !view && (
            <Button variant="ghost" size="sm" onClick={retryLoad}>
              {t('chat.turn.retry')}
            </Button>
          )}
          {activityBlocks.map((block, idx) => (
            <ProcessBlock
              key={block.block_id}
              turnId={turnId}
              sessionId={sessionId}
              block={block}
              reference={reference}
              clickDocumentButton={clickDocumentButton}
              isLiveStep={isProcessActive && idx === lastActivityIndex}
            />
          ))}
        </ChatCollapsible>
      )}

      {!open &&
        steerBlocks.map((block) => (
          <ProcessBlock
            key={block.block_id}
            turnId={turnId}
            sessionId={sessionId}
            block={block}
            reference={reference}
            clickDocumentButton={clickDocumentButton}
          />
        ))}

      {errorBlocks.map((block) => (
        <ProcessBlock
          key={block.block_id}
          turnId={turnId}
          sessionId={sessionId}
          block={block}
          reference={reference}
          clickDocumentButton={clickDocumentButton}
        />
      ))}

      {problem &&
        [
          'failed',
          'interrupted',
          'rejected',
          'unknown',
          'unsaved',
          'recovering',
        ].includes(problem) && (
          <p role="status" className="text-xs text-text-secondary">
            {t(`chat.turn.${problem}`)}
          </p>
        )}

      {canSend && item.interaction?.kind === 'question' && item.attempt_id && (
        <TurnQuestionCard
          key={item.interaction.request_id}
          chatId={chatId}
          sessionId={sessionId}
          turnId={turnId}
          attemptId={item.attempt_id}
          question={item.interaction}
        />
      )}
    </>
  );
}
