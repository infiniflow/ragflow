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

import { Button } from '@/components/ui/button';
import { Textarea } from '@/components/ui/textarea';
import { RAGFlowTooltip } from '@/components/ui/tooltip';
import type { IDialog } from '@/interfaces/database/chat';
import {
  Check,
  ChevronDown,
  ChevronUp,
  CircleStop,
  CornerDownRight,
  ListEnd,
  Pencil,
  Send,
  Trash2,
  X,
} from 'lucide-react';
import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { v4 as uuid } from 'uuid';
import {
  changeQueue,
  discardDraft,
  immediateAction,
  sendNow,
  checkQueuedMessage,
} from './run-stream';
import { useChatStreamStore, type QueuedMessage } from './store';

const actionIcons = {
  steer: <CornerDownRight className="size-3.5" />,
  interrupt: <CircleStop className="size-3.5" />,
  send: <Send className="size-3.5" />,
};

function QueueEntry({
  item,
  first,
  restoring,
}: {
  item: QueuedMessage;
  first: boolean;
  restoring: boolean;
}) {
  const { t } = useTranslation();
  const [text, setText] = useState(item.question);
  const { sessionId, clientMessageId: key, state, editing } = item;
  const entry = useChatStreamStore((s) => s.sessions[sessionId]);
  const action = entry.isStreaming
    ? immediateAction(item, entry.messages.at(-1), entry.current)
    : 'send';
  const shortcut = /Mac|iPhone|iPad/.test(navigator.platform)
    ? '⌘⇧↵'
    : 'Ctrl+Shift+Enter';
  const edit = () => {
    setText(item.question);
    changeQueue(sessionId, key, { editing: true });
  };
  const cancel = () => changeQueue(sessionId, key, { editing: false });
  const save = () => {
    if (!text.trim()) return;
    changeQueue(sessionId, key, {
      clientMessageId: uuid(),
      question: text.trim(),
      editing: false,
      state: undefined,
    });
  };
  const confirm = () =>
    changeQueue(sessionId, key, {
      clientMessageId: uuid(),
      ...item.replacement,
      replacement: undefined,
      state: undefined,
    });
  const remove = () => discardDraft(item);
  const send = () => void sendNow(sessionId, key);
  const check = () => void checkQueuedMessage(item);
  const locked =
    state === 'waiting' ||
    state === 'sending' ||
    state === 'steering' ||
    state === 'unknown' ||
    state === 'not_found';
  return (
    <li className="flex min-w-0 flex-wrap items-center gap-1.5 py-1.5 text-sm">
      {editing ? (
        <Textarea
          autoFocus
          className="min-h-9 min-w-0 flex-1 basis-48 rounded-lg border border-border-default bg-bg-base px-2 py-1"
          autoSize={{ minRows: 1, maxRows: 4 }}
          aria-label={t('common.edit')}
          value={text}
          onChange={(e) => setText(e.target.value)}
          onKeyDown={(event) => {
            if (event.nativeEvent.isComposing || event.keyCode === 229) return;
            if (event.key === 'Escape') cancel();
            if (event.key === 'Enter' && !event.shiftKey) {
              event.preventDefault();
              save();
            }
          }}
        />
      ) : (
        <span className="min-w-0 flex-1 basis-32 break-words">
          {item.question}
          {item.files?.map((file, index) => (
            <span
              key={`${index}/${file.name}`}
              className="ml-2 text-text-secondary"
            >
              {file.name}
              {state === 'attachment_unavailable' && (
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() =>
                    changeQueue(sessionId, key, {
                      files: item.files?.filter((f) => f !== file),
                      clientMessageId: uuid(),
                      state: undefined,
                    })
                  }
                >
                  {t('common.remove')}
                </Button>
              )}
            </span>
          ))}
        </span>
      )}
      {state && (
        <span
          role="status"
          className="max-w-48 break-words text-text-secondary"
        >
          {t(`chat.turn.${state}`)}
        </span>
      )}
      {editing ? (
        <div className="flex shrink-0 items-center gap-0.5 text-text-secondary">
          <RAGFlowTooltip asChild tooltip={t('common.cancel')}>
            <Button
              type="button"
              aria-label={t('common.cancel')}
              size="icon-sm"
              variant="ghost"
              onClick={cancel}
            >
              <X className="size-3.5" />
            </Button>
          </RAGFlowTooltip>
          <RAGFlowTooltip asChild tooltip={t('common.save')}>
            <Button
              type="button"
              aria-label={t('common.save')}
              size="icon-sm"
              variant="ghost"
              onClick={save}
              disabled={!text.trim()}
              className="text-accent-primary hover:text-accent-primary"
            >
              <Check className="size-3.5" />
            </Button>
          </RAGFlowTooltip>
        </div>
      ) : (
        <div className="flex shrink-0 items-center gap-0.5 text-text-secondary">
          {!locked && (
            <RAGFlowTooltip asChild tooltip={t('common.edit')}>
              <Button
                type="button"
                aria-label={t('common.edit')}
                variant="ghost"
                size="icon-sm"
                onClick={edit}
              >
                <Pencil className="size-3.5" />
              </Button>
            </RAGFlowTooltip>
          )}
          {action && !state && (
            <RAGFlowTooltip
              asChild
              tooltip={
                <span>
                  {t(`chat.turn.${action}`)} · {t(`chat.turn.${action}Hint`)}
                  {first && <kbd className="ml-2">{shortcut}</kbd>}
                </span>
              }
            >
              <Button
                type="button"
                aria-label={t(`chat.turn.${action}`)}
                size="icon-sm"
                variant="ghost"
                onClick={send}
                disabled={
                  restoring || !!entry.priority || !!entry.dispatchBlocked
                }
              >
                {actionIcons[action]}
              </Button>
            </RAGFlowTooltip>
          )}
          {(!locked || state === 'not_found') && (
            <RAGFlowTooltip asChild tooltip={t('common.remove')}>
              <Button
                type="button"
                aria-label={t('common.remove')}
                variant="ghost"
                size="icon-sm"
                onClick={remove}
              >
                <Trash2 className="size-3.5" />
              </Button>
            </RAGFlowTooltip>
          )}
          {state === 'changed' && (
            <Button size="sm" onClick={confirm}>
              {t('chat.turn.useSettings')}
            </Button>
          )}
          {(state === 'unknown' || state === 'not_found') && (
            <Button
              size="sm"
              onClick={check}
              disabled={
                state === 'not_found' && (restoring || !!entry.dispatchBlocked)
              }
            >
              {t(state === 'unknown' ? 'chat.turn.check' : 'chat.turn.retry')}
            </Button>
          )}
          {state === 'rejected' && (
            <Button
              size="sm"
              variant="outline"
              onClick={() =>
                changeQueue(sessionId, key, {
                  clientMessageId: uuid(),
                  state: undefined,
                })
              }
            >
              {t('chat.turn.retry')}
            </Button>
          )}
        </div>
      )}
    </li>
  );
}

export function ChatQueue({
  sessionId,
  chat,
  userId,
  restoring,
}: {
  sessionId: string;
  chat: IDialog;
  userId: string;
  restoring: boolean;
}) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(true);
  const listId = useId();
  const Chevron = open ? ChevronUp : ChevronDown;
  const queue = useChatStreamStore((s) => s.sessions[sessionId]?.queue);
  const items = queue?.filter(
    (x) =>
      x.userId === userId &&
      x.tenantId === chat.tenant_id &&
      x.chatId === chat.id,
  );
  if (!items?.length) return null;
  return (
    <section className="mb-2 min-w-0 rounded-xl border border-border-default bg-bg-card px-3 py-1.5">
      <Button
        variant="ghost"
        size="sm"
        className="flex w-full justify-start gap-2 px-1 text-xs text-text-secondary"
        aria-expanded={open}
        aria-controls={listId}
        onClick={() => setOpen(!open)}
      >
        <ListEnd className="size-3.5" />
        {t('chat.turn.localQueue', { count: items.length })}
        <Chevron className="size-3.5" />
      </Button>
      <ul
        id={listId}
        hidden={!open}
        className="max-h-48 divide-y divide-border-default overflow-auto px-1"
      >
        {items.map((item, index) => (
          <QueueEntry
            key={item.clientMessageId}
            item={item}
            restoring={restoring}
            first={index === 0}
          />
        ))}
      </ul>
    </section>
  );
}
