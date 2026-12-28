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

/**
 * Chat completion SSE streaming.
 *
 * NOTE on the network layering convention (see web/AGENTS.md): this file
 * deliberately uses the native `fetch` API instead of the shared axios instance
 * in `@/utils/next-request`. Streaming requires access to the raw
 * `Response.body` `ReadableStream`, which axios cannot expose in the browser.
 * This mirrors the pre-existing SSE approach in `useSendMessageWithSse`
 * (`src/hooks/logic-hooks.ts`), but keeps `api.completionUrl` and the parsing
 * loop out of the hook layer.
 */
import { Authorization } from '@/constants/authorization';
import {
  ChatTurn,
  IAnswer,
  IMessage,
  TurnBlock,
  Variable,
} from '@/interfaces/database/chat';
import { registerNextServer } from '@/utils/register-server';
import api from '@/utils/api';
import { getAuthorization } from '@/utils/authorization-util';
import { EventSourceParserStream } from 'eventsource-parser/stream';

export type ChatCompletionStreamParams = {
  clientMessageId?: string;
  configVersion?: string;
  chatId?: string;
  sessionId: string;
  question: string;
  files?: IMessage['files'];
  enableThinking?: string;
  enableInternet?: boolean;
  llmSetting?: Variable;
};

export type CompletionChunk = Partial<IAnswer> & {
  code?: number;
  message?: string;
  seq?: number;
  session_id?: string;
  block_id?: string;
  delta_kind?: 'answer' | 'reasoning' | 'narration';
  duplicate?: boolean;
  think_event?: Omit<Partial<TurnBlock>, 'kind'> & { kind: string };
  final?: boolean;
  generate_title?: boolean;
  start_to_think?: boolean;
  end_to_think?: boolean;
};

function normalizeThinkingForRequest(thinking?: Variable['thinking']) {
  if (thinking === 'enabled' || thinking === 'disabled') return thinking;
  return undefined;
}

export function requestChatCompletionStream(
  {
    chatId,
    sessionId,
    question,
    files,
    enableThinking,
    enableInternet,
    llmSetting,
    configVersion,
    clientMessageId,
  }: ChatCompletionStreamParams,
  signal: AbortSignal,
) {
  const {
    temperature,
    top_p,
    frequency_penalty,
    presence_penalty,
    max_tokens,
    thinking,
  } = llmSetting ?? {};
  const requestThinking = normalizeThinkingForRequest(thinking);

  return fetch(api.completionUrl, {
    method: 'POST',
    headers: {
      [Authorization]: getAuthorization(),
      'Content-Type': 'application/json',
    },
    body: JSON.stringify({
      chat_id: chatId,
      session_id: sessionId,
      question,
      ...(clientMessageId && chatId
        ? {
            turn_view_version: 1,
            client_message_id: clientMessageId,
            config_version: configVersion,
          }
        : {}),
      files,
      reasoning: Number(enableThinking),
      internet: enableInternet,
      ...(temperature === undefined ? {} : { temperature }),
      ...(top_p === undefined ? {} : { top_p }),
      ...(frequency_penalty === undefined ? {} : { frequency_penalty }),
      ...(presence_penalty === undefined ? {} : { presence_penalty }),
      ...(max_tokens === undefined ? {} : { max_tokens }),
      ...(requestThinking === undefined ? {} : { thinking: requestThinking }),
    }),
    signal,
  });
}

/**
 * A transport terminator does not confirm persistence. The turn writer owns
 * the terminal state, and the caller reconciles missing or invalid frames.
 */
export async function* parseCompletionEventStream(
  response: Response,
): AsyncGenerator<CompletionChunk> {
  const reader = response.body
    ?.pipeThrough(new TextDecoderStream())
    .pipeThrough(new EventSourceParserStream())
    .getReader();

  if (!reader) throw new Error('Missing chat response stream');
  try {
    for (;;) {
      const chunk = await reader.read();
      if (chunk.done) return;
      const { data, code, message } = JSON.parse(chunk.value.data);
      if (data === true) return;
      if (!data || typeof data !== 'object' || Array.isArray(data))
        throw new Error('Invalid chat frame');
      if (code && !data.creation) {
        if (typeof data.answer !== 'string' || !data.answer)
          throw new Error('Chat request failed');
        yield {
          answer: data.answer,
          code,
          message,
          phase: 'failed',
          final: true,
        };
        return;
      }
      yield code ? { ...data, code, message } : data;
    }
  } finally {
    void reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}

const requests = registerNextServer({
  lookup: { url: api.chatTurns, method: 'get' },
  interrupt: { url: api.chatTurns, method: 'post' },
  history: { url: api.getSession, method: 'get' },
});

export async function fetchTurn(
  chatId: string,
  sessionId: string,
  turnId?: string,
  clientMessageId?: string,
): Promise<ChatTurn> {
  const url = api.chatTurns(chatId, sessionId);
  const { data } = await requests.lookup(
    {
      url: turnId ? `${url}/${encodeURIComponent(turnId)}` : url,
      timeout: 10000,
      params: { client_message_id: clientMessageId },
    },
    true,
  );
  if (data.code !== 0) throw new Error(data.message);
  return data.data;
}

export async function fetchTurnView(
  chatId: string,
  sessionId: string,
  turnId: string,
) {
  const { data } = await requests.lookup(
    {
      url: `${api.chatTurns(chatId, sessionId)}/${encodeURIComponent(turnId)}/view`,
      params: { include_reference: true },
    },
    true,
  );
  if (data.code !== 0) throw new Error(data.message);
  return data.data;
}

export async function interruptTurn(
  chatId: string,
  sessionId: string,
  turnId: string,
  attemptId: string,
  operationId: string,
): Promise<ChatTurn> {
  const { data } = await requests.interrupt(
    {
      url: `${api.chatTurns(chatId, sessionId)}/${encodeURIComponent(turnId)}/interrupt`,
      data: { attempt_id: attemptId, operation_id: operationId },
      timeout: 12000,
    },
    true,
  );
  if (data.code !== 0 && !data.data?.status) throw new Error(data.message);
  return data.data;
}

export async function fetchSessionHistory(
  chatId: string,
  sessionId: string,
): Promise<IMessage[]> {
  const { data } = await requests.history(
    {
      url: api.getSession(chatId, sessionId),
      timeout: 10000,
      params: { include_reference: true, include_prompt: true },
    },
    true,
  );
  if (data.code !== 0) throw new Error(data.message);
  return data.data.messages;
}
