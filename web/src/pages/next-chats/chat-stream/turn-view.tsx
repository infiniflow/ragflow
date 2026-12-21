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
import { fetchTurnView } from '@/services/chat-completion-stream';
import {
  Check,
  ChevronRight,
  Clock3,
  CornerDownRight,
  LoaderCircle,
  Terminal,
  Search,
} from 'lucide-react';
import { memo, useEffect, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useChatStreamStore } from './store';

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

function Disclosure({
  id,
  sessionId,
  title,
  children,
  open = false,
}: {
  id: string;
  sessionId: string;
  title: ReactNode;
  children: ReactNode;
  open?: boolean;
}) {
  const expanded = useChatStreamStore(
    (s) => s.sessions[sessionId]?.expanded?.[id] ?? open,
  );
  const toggle = () => {
    const state = useChatStreamStore.getState();
    state.patchSession(sessionId, {
      expanded: { ...state.sessions[sessionId]?.expanded, [id]: !expanded },
    });
  };
  return (
    <div className="min-w-0">
      <Button
        variant="static"
        size="auto"
        type="button"
        aria-expanded={expanded}
        onClick={toggle}
        className="flex max-w-full min-w-0 items-center gap-2 rounded-md py-1 text-left text-sm whitespace-normal text-text-secondary hover:text-text-primary"
      >
        <ChevronRight
          size={14}
          className={expanded ? 'shrink-0 rotate-90' : 'shrink-0'}
        />
        {title}
      </Button>
      {expanded && (
        <div className="ml-1.5 min-w-0 border-l border-border-default pl-4 text-sm break-words">
          {children}
        </div>
      )}
    </div>
  );
}

const ProcessBlock = memo(function ProcessStep({
  block,
  sessionId,
  turnId,
  reference,
  clickDocumentButton,
  streaming,
}: { block: TurnBlock; turnId: string; streaming: boolean } & Pick<
  Props,
  'sessionId' | 'reference' | 'clickDocumentButton'
>) {
  const { t } = useTranslation();
  const id = turnId + '/' + block.block_id;
  const ms = block.duration_ms ?? 0;
  const duration =
    ms < 1 ? '' : ms < 100 ? `${ms}ms` : `${(ms / 1000).toFixed(1)}s`;
  if (block.kind === 'truncated')
    return (
      <p className="text-text-secondary">
        {t('chat.turn.truncated', {
          count: block.omitted_blocks ?? 0,
          bytes: block.omitted_bytes,
        })}
      </p>
    );
  if (block.kind === 'error')
    return (
      <p role="alert" className="break-words">
        {block.message}
      </p>
    );
  if (block.kind === 'interaction') {
    const action = block.interaction;
    if (!action || action.kind === 'question') return null;
    return (
      <div className="my-2 flex min-w-0 flex-wrap items-start gap-x-2 gap-y-1 rounded-lg bg-bg-card px-3 py-2">
        {action.kind === 'steer' && (
          <span className="inline-flex items-center gap-1 font-medium text-text-secondary">
            <CornerDownRight className="size-3.5" />
            {t('chat.turn.steer')}
          </span>
        )}
        <span className="min-w-0 flex-1 basis-48 whitespace-pre-wrap break-words">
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
  if (block.kind === 'tool') {
    const status = t(
      block.status === 'failed'
        ? 'chat.turn.toolFailed'
        : `chat.turn.${block.status}`,
      { defaultValue: block.status ?? '' },
    );
    if (block.stage === 'shell') {
      const command = block.args?.replace(/ …$/, '') || t('chat.turn.command');
      const title = CommandTitles[block.status ?? ''];
      const elapsed = block.duration_ms === 0 ? '<1ms' : duration;
      return (
        <Disclosure
          id={id}
          sessionId={sessionId}
          title={
            <>
              <Terminal size={14} className="shrink-0" />
              <span
                className={`min-w-0 break-words ${block.status === 'failed' ? 'text-state-error' : ''}`}
              >
                {title ? t(title, { command }) : command}
              </span>
              {elapsed && (
                <span className="shrink-0 text-xs tabular-nums">{elapsed}</span>
              )}
            </>
          }
        >
          <div className="my-1 flex flex-col gap-1.5 rounded-lg bg-bg-card px-3 py-2">
            {block.args && <code className="break-all">{block.args}</code>}
            <div className="flex items-center gap-1.5 text-xs text-text-secondary">
              {block.status === 'completed' && <Check size={13} />}
              {status}
              {block.exit_code != null && (
                <span>
                  · {t('chat.turn.exitCode', { code: block.exit_code })}
                </span>
              )}
            </div>
          </div>
        </Disclosure>
      );
    }
    return (
      <Disclosure
        id={id}
        sessionId={sessionId}
        title={
          <>
            <Search size={14} />
            <span className="min-w-0 break-all">
              {block.tool || block.stage}
            </span>
            <span>{status}</span>
            {duration}
          </>
        }
      >
        {block.args && (
          <code className="whitespace-pre-wrap break-all">{block.args}</code>
        )}
        <p className="whitespace-pre-wrap break-words">{block.summary}</p>
      </Disclosure>
    );
  }
  const content = (
    <MarkdownContent
      structured
      loading={false}
      streaming={streaming}
      content={block.text ?? ''}
      reference={reference}
      clickDocumentButton={clickDocumentButton}
    />
  );
  if (block.kind === 'answer') return content;
  return (
    <Disclosure
      id={id}
      sessionId={sessionId}
      title={
        <>
          {t(
            block.duration_ms === undefined
              ? 'chat.thinking'
              : 'chat.turn.reasoning',
          )}{' '}
          {duration}
        </>
      }
    >
      {content}
    </Disclosure>
  );
});

function workGroups(blocks: TurnBlock[]) {
  const groups: TurnBlock[][] = [];
  let current: TurnBlock[] = [];
  for (const block of blocks) {
    if (block.kind === 'tool' || block.kind === 'reasoning') {
      if (!current.length) groups.push(current);
      current.push(block);
    } else {
      groups.push([block]);
      current = [];
    }
  }
  return groups;
}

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
  const live =
    phase === 'running' ||
    phase === 'starting' ||
    phase === 'waiting_input' ||
    phase === 'stopping';
  const open = useChatStreamStore(
    (s) => s.sessions[sessionId]?.expanded?.[turnId] ?? live,
  );
  const view = item.turn_view ?? loaded;
  useEffect(() => {
    if (
      !open ||
      !chatId ||
      !userId ||
      !item.has_turn_view ||
      item.turn_view ||
      loaded
    )
      return;
    let active = true;
    void fetchTurnView(chatId, sessionId, turnId)
      .then((data) => {
        if (active && data?.version === 1 && data.turn_id === turnId)
          setLoaded(data);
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
    canSend,
    loaded,
  ]);
  const blocks = view?.blocks ?? [];
  const duration = Math.round(
    (view?.elapsed_ms ?? item.elapsed_ms ?? 0) / 1000,
  );
  const title = live
    ? t(`chat.turn.${phase}`)
    : duration
      ? t('chat.turn.elapsed', { seconds: duration })
      : t('chat.turn.process');
  const render = (block: TurnBlock) => (
    <ProcessBlock
      key={block.block_id}
      turnId={turnId}
      sessionId={sessionId}
      block={block}
      streaming={live}
      reference={reference}
      clickDocumentButton={clickDocumentButton}
    />
  );
  const retryLoad = () => {
    setFailed(false);
    setRetry((value) => value + 1);
  };
  const problem =
    item.error_code === 'save_failed'
      ? 'unsaved'
      : item.incomplete
        ? 'unknown'
        : phase;
  return (
    <>
      {(live || blocks.length > 0 || (item.has_turn_view && !view)) && (
        <Disclosure
          id={turnId}
          sessionId={sessionId}
          open={live}
          title={
            <>
              {live ? (
                <LoaderCircle size={14} className="motion-safe:animate-spin" />
              ) : (
                <Clock3 size={14} />
              )}
              {title}
            </>
          }
        >
          {failed && !view && (
            <Button variant="ghost" size="sm" onClick={retryLoad}>
              {t('chat.turn.retry')}
            </Button>
          )}
          {workGroups(blocks.filter((block) => block.kind !== 'error')).map(
            (group) => {
              if (group.length === 1) return render(group[0]);
              const tools = group.filter((b) => b.kind === 'tool');
              const commands = tools.filter((b) => b.stage === 'shell').length;
              const summary = [
                tools.length > commands &&
                  t('chat.turn.tools', { count: tools.length - commands }),
                commands > 0 && t('chat.turn.commands', { count: commands }),
              ]
                .filter(Boolean)
                .join(' · ');
              return (
                <Disclosure
                  key={group[0].block_id}
                  id={`${turnId}/group/${group[0].block_id}`}
                  sessionId={sessionId}
                  open={live}
                  title={summary || t('chat.turn.reasoning')}
                >
                  {group.map(render)}
                </Disclosure>
              );
            },
          )}
        </Disclosure>
      )}
      {!open &&
        blocks
          .filter((block) => block.interaction?.kind === 'steer')
          .map(render)}
      {blocks.filter((block) => block.kind === 'error').map(render)}
      {problem &&
        [
          'failed',
          'interrupted',
          'rejected',
          'unknown',
          'unsaved',
          'recovering',
        ].includes(problem) && (
          <p role="status" className="text-sm text-text-secondary">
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
