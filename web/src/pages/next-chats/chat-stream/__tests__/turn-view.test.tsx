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

import { MessageType } from '@/constants/chat';
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react';
import { useChatStreamStore } from '../store';
import { ChatTurnView } from '../turn-view';
import { ChatWorkingBar } from '../working-bar';

jest.mock('@/components/markdown-content', () => ({
  __esModule: true,
  default: ({ content }: { content: string }) => <div>{content}</div>,
}));

jest.mock('@/ee/components/turn-question-card', () => ({
  __esModule: true,
  default: () => <div data-testid="turn-question-card" />,
}));

jest.mock('@/services/chat-completion-stream', () => ({
  fetchTurnView: jest.fn(),
}));

jest.mock('react-i18next', () => ({
  useTranslation: () => ({
    t: (key: string, opts?: Record<string, unknown>) =>
      opts?.count !== undefined
        ? `${key}:${opts.count}`
        : opts?.tool !== undefined
          ? `${key}:${opts.tool}`
          : key,
  }),
}));

const EmptyRef = { chunks: [], doc_aggs: [], total: 0 };

function makeTurnMessage(overrides: Record<string, unknown> = {}) {
  return {
    id: 'msg-1',
    role: MessageType.Assistant,
    content: '',
    turn_id: 'turn-1',
    turn_view_version: 1,
    phase: 'running' as const,
    turn_view: {
      version: 1 as const,
      turn_id: 'turn-1',
      phase: 'running' as const,
      blocks: [
        {
          block_id: 'r1',
          attempt_id: 'a1',
          kind: 'reasoning' as const,
          text: 'Inspecting LB99 column records',
        },
        {
          block_id: 't1',
          attempt_id: 'a1',
          kind: 'tool' as const,
          tool: 'grep_chunks',
          status: 'running',
          summary: 'LB99',
        },
      ],
    },
    ...overrides,
  };
}

describe('ChatTurnView auto-collapse', () => {
  beforeEach(() => {
    useChatStreamStore.setState({ sessions: {} });
    useChatStreamStore.getState().ensureSession('s1', 'c1');
  });

  it('auto-opens while thinking/calling tools and auto-collapses when answer starts streaming', () => {
    const { rerender } = render(
      <ChatTurnView
        item={makeTurnMessage()}
        chatId="c1"
        sessionId="s1"
        userId="u1"
        reference={EmptyRef}
        canSend
      />,
    );

    const activity = screen.getByTestId('chat-turn-activity');
    const toggleBtn = activity.querySelector('button[aria-expanded]');
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'true');

    // Answer text begins arriving while turn is still running -> auto-collapses.
    rerender(
      <ChatTurnView
        item={makeTurnMessage({ content: 'No LB99 record found.' })}
        chatId="c1"
        sessionId="s1"
        userId="u1"
        reference={EmptyRef}
        canSend
      />,
    );
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'false');

    // Turn finishes -> remains collapsed.
    rerender(
      <ChatTurnView
        item={makeTurnMessage({
          content: 'No LB99 record found.',
          phase: 'completed',
        })}
        chatId="c1"
        sessionId="s1"
        userId="u1"
        reference={EmptyRef}
        canSend
      />,
    );
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'false');
  });

  it('follows live reasoning preview growth while smoothing rendered text', async () => {
    const { rerender } = render(
      <ChatTurnView
        item={makeTurnMessage({
          turn_view: {
            version: 1,
            turn_id: 'turn-1',
            phase: 'running',
            blocks: [
              {
                block_id: 'r1',
                attempt_id: 'a1',
                kind: 'reasoning',
                text: 'First chunk',
              },
            ],
          },
        })}
        chatId="c1"
        sessionId="s1"
        userId="u1"
        reference={EmptyRef}
        canSend
      />,
    );

    const preview = screen
      .getByTestId('process-step-r1')
      .querySelector('.max-h-28');
    expect(preview).toBeInstanceOf(HTMLDivElement);
    if (!(preview instanceof HTMLDivElement)) return;

    let scrollHeight = 100;
    let scrollTop = 0;
    Object.defineProperty(preview, 'scrollHeight', {
      configurable: true,
      get: () => scrollHeight,
    });
    Object.defineProperty(preview, 'scrollTop', {
      configurable: true,
      get: () => scrollTop,
      set: (value: number) => {
        scrollTop = value;
      },
    });

    scrollHeight = 220;
    rerender(
      <ChatTurnView
        item={makeTurnMessage({
          turn_view: {
            version: 1,
            turn_id: 'turn-1',
            phase: 'running',
            blocks: [
              {
                block_id: 'r1',
                attempt_id: 'a1',
                kind: 'reasoning',
                text: 'First chunk with rendered growth',
              },
            ],
          },
        })}
        chatId="c1"
        sessionId="s1"
        userId="u1"
        reference={EmptyRef}
        canSend
      />,
    );

    await waitFor(() => expect(scrollTop).toBe(220));
  });

  it('respects manual user toggle over automatic collapse', () => {
    const { rerender } = render(
      <ChatTurnView
        item={makeTurnMessage({
          content: 'Streaming answer',
          phase: 'running',
        })}
        chatId="c1"
        sessionId="s1"
        userId="u1"
        reference={EmptyRef}
        canSend
      />,
    );

    const toggleBtn = screen
      .getByTestId('chat-turn-activity')
      .querySelector('button[aria-expanded]') as HTMLButtonElement;
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'false');

    // User manually opens it.
    act(() => {
      fireEvent.click(toggleBtn);
    });
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'true');

    // Turn completes -> stays open because user explicitly expanded it.
    rerender(
      <ChatTurnView
        item={makeTurnMessage({
          content: 'Final answer',
          phase: 'completed',
        })}
        chatId="c1"
        sessionId="s1"
        userId="u1"
        reference={EmptyRef}
        canSend
      />,
    );
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'true');
  });

  it('auto-expands the newest step and collapses the previous step when a new tool call arrives', () => {
    const stepToggle = (blockId: string) =>
      screen
        .getByTestId(`process-step-${blockId}`)
        .querySelector('button[aria-expanded]') as HTMLButtonElement;

    // 1. Only reasoning step -> reasoning is open.
    const { rerender } = render(
      <ChatTurnView
        item={makeTurnMessage({
          turn_view: {
            version: 1,
            turn_id: 'turn-1',
            phase: 'running',
            blocks: [
              {
                block_id: 'r1',
                attempt_id: 'a1',
                kind: 'reasoning',
                text: 'Analyzing table structure',
              },
            ],
          },
        })}
        chatId="c1"
        sessionId="s1"
        userId="u1"
        reference={EmptyRef}
        canSend
      />,
    );

    expect(stepToggle('r1')).toHaveAttribute('aria-expanded', 'true');

    // 2. Tool call A arrives -> reasoning auto-collapses, Tool A auto-expands.
    rerender(
      <ChatTurnView
        item={makeTurnMessage({
          turn_view: {
            version: 1,
            turn_id: 'turn-1',
            phase: 'running',
            blocks: [
              {
                block_id: 'r1',
                attempt_id: 'a1',
                kind: 'reasoning',
                text: 'Analyzing table structure',
                duration_ms: 800,
              },
              {
                block_id: 't1',
                attempt_id: 'a1',
                kind: 'tool',
                tool: 'grep_chunks',
                status: 'running',
                args: 'query="LB99"',
                summary: 'Searching LB99',
              },
            ],
          },
        })}
        chatId="c1"
        sessionId="s1"
        userId="u1"
        reference={EmptyRef}
        canSend
      />,
    );

    expect(stepToggle('r1')).toHaveAttribute('aria-expanded', 'false');
    expect(stepToggle('t1')).toHaveAttribute('aria-expanded', 'true');

    // 3. Tool call B arrives -> Tool A auto-collapses, Tool B auto-expands.
    rerender(
      <ChatTurnView
        item={makeTurnMessage({
          turn_view: {
            version: 1,
            turn_id: 'turn-1',
            phase: 'running',
            blocks: [
              {
                block_id: 'r1',
                attempt_id: 'a1',
                kind: 'reasoning',
                text: 'Analyzing table structure',
                duration_ms: 800,
              },
              {
                block_id: 't1',
                attempt_id: 'a1',
                kind: 'tool',
                tool: 'grep_chunks',
                status: 'completed',
                args: 'query="LB99"',
                summary: 'Found 6 chunks',
                duration_ms: 83,
              },
              {
                block_id: 't2',
                attempt_id: 'a1',
                kind: 'tool',
                tool: 'search_semantic_chunks',
                status: 'running',
                args: 'query="99号柱"',
                summary: 'Searching semantic chunks',
              },
            ],
          },
        })}
        chatId="c1"
        sessionId="s1"
        userId="u1"
        reference={EmptyRef}
        canSend
      />,
    );

    expect(stepToggle('r1')).toHaveAttribute('aria-expanded', 'false');
    expect(stepToggle('t1')).toHaveAttribute('aria-expanded', 'false');
    expect(stepToggle('t2')).toHaveAttribute('aria-expanded', 'true');
  });

  it('re-expands for follow-up tool rounds after an interleaved intermediate answer block', () => {
    const item = makeTurnMessage({
      content: '',
      turn_view: {
        version: 1,
        turn_id: 'turn-1',
        phase: 'running',
        blocks: [
          {
            block_id: 't1',
            attempt_id: 'a1',
            kind: 'tool',
            tool: 'grep_chunks',
            status: 'completed',
            summary: 'Matched 3 chunks',
          },
          {
            block_id: 'ans1',
            attempt_id: 'a1',
            kind: 'answer',
            text: 'Checking one more table...',
          },
          {
            block_id: 't2',
            attempt_id: 'a1',
            kind: 'tool',
            tool: 'search_semantic_chunks',
            status: 'running',
            summary: 'Searching appendix',
          },
        ],
      },
    });

    render(
      <ChatTurnView
        item={item}
        chatId="chat-1"
        sessionId="session-1"
        userId="user-1"
        reference={{ chunks: [], doc_aggs: [], total: 0 }}
        canSend
      />,
    );

    const turnToggle = screen
      .getByTestId('chat-turn-activity')
      .querySelector('button');
    expect(turnToggle).toHaveAttribute('aria-expanded', 'true');

    const stepToggle = (id: string) =>
      screen.getByTestId(`process-step-${id}`).querySelector('button');
    expect(stepToggle('t1')).toHaveAttribute('aria-expanded', 'false');
    expect(stepToggle('t2')).toHaveAttribute('aria-expanded', 'true');
  });

  it('transitions from live content back to expanded process when a follow-up tool archives an intermediate answer', () => {
    const { rerender } = render(
      <ChatTurnView
        item={makeTurnMessage({
          content: 'Checking one more table...',
          turn_view: {
            version: 1,
            turn_id: 'turn-1',
            phase: 'running',
            blocks: [
              {
                block_id: 't1',
                attempt_id: 'a1',
                kind: 'tool',
                tool: 'grep_chunks',
                status: 'completed',
              },
            ],
          },
        })}
        chatId="chat-1"
        sessionId="session-1"
        userId="user-1"
        reference={{ chunks: [], doc_aggs: [], total: 0 }}
        canSend
      />,
    );

    const getTurnToggle = () =>
      screen.getByTestId('chat-turn-activity').querySelector('button');
    expect(getTurnToggle()).toHaveAttribute('aria-expanded', 'false');

    rerender(
      <ChatTurnView
        item={makeTurnMessage({
          content: '',
          turn_view: {
            version: 1,
            turn_id: 'turn-1',
            phase: 'running',
            blocks: [
              {
                block_id: 't1',
                attempt_id: 'a1',
                kind: 'tool',
                tool: 'grep_chunks',
                status: 'completed',
              },
              {
                block_id: 'ans1',
                attempt_id: 'a1',
                kind: 'answer',
                text: 'Checking one more table...',
              },
              {
                block_id: 't2',
                attempt_id: 'a1',
                kind: 'tool',
                tool: 'search_semantic_chunks',
                status: 'running',
              },
            ],
          },
        })}
        chatId="chat-1"
        sessionId="session-1"
        userId="user-1"
        reference={{ chunks: [], doc_aggs: [], total: 0 }}
        canSend
      />,
    );

    expect(getTurnToggle()).toHaveAttribute('aria-expanded', 'true');
  });

  it('preserves streamed reasoning blocks in store when the terminal frame returns empty blocks so thinking folds consistently', () => {
    const store = useChatStreamStore.getState();
    const controller = new AbortController();
    store.ensureSession('session-1', 'chat-1');
    store.appendQuestion('session-1', {
      id: 'm1',
      role: MessageType.User,
      content: 'e',
      conversationId: 'session-1',
    });
    store.beginStream('session-1', controller);

    // Live frame shows a reasoning block.
    store.applyAnswer(
      'session-1',
      {
        id: 'm1',
        answer: '',
        turn_id: 'turn-1',
        phase: 'running',
        turn_view_version: 1,
        turn_view: {
          version: 1,
          turn_id: 'turn-1',
          phase: 'running',
          blocks: [
            {
              block_id: 'b1',
              attempt_id: 'a1',
              kind: 'reasoning',
              text: 'Streamed thinking draft...',
            },
          ],
        },
      },
      controller,
    );

    // Terminal frame arrives with empty turn_view.blocks (deduplicated by backend).
    store.applyAnswer(
      'session-1',
      {
        id: 'm1',
        answer: 'Final answer',
        turn_id: 'turn-1',
        phase: 'completed',
        turn_view_version: 1,
        turn_view: {
          version: 1,
          turn_id: 'turn-1',
          phase: 'completed',
          elapsed_ms: 800,
          blocks: [],
        },
      },
      controller,
    );
    store.endStream('session-1', controller);

    const saved = useChatStreamStore
      .getState()
      .sessions['session-1']?.messages.at(-1);
    expect(saved).toBeDefined();
    if (!saved) return;
    expect(saved.turn_view?.blocks).toHaveLength(1);
    expect(saved.turn_view?.blocks[0]).toMatchObject({
      kind: 'reasoning',
      text: 'Streamed thinking draft...',
    });

    // Renders collapsed above the final answer, matching tool-call behavior.
    render(
      <ChatTurnView
        item={saved}
        chatId="chat-1"
        sessionId="session-1"
        userId="user-1"
        reference={{ chunks: [], doc_aggs: [], total: 0 }}
        canSend
      />,
    );
    const turnToggle = screen
      .getByTestId('chat-turn-activity')
      .querySelector('button');
    expect(turnToggle).toHaveAttribute('aria-expanded', 'false');
  });

  it('renders localized status indication for interrupted non-shell tools', () => {
    render(
      <ChatTurnView
        item={makeTurnMessage({
          phase: 'running',
          content: '',
          turn_view: {
            version: 1,
            turn_id: 'turn-1',
            phase: 'running',
            blocks: [
              {
                block_id: 't-int',
                attempt_id: 'a1',
                kind: 'tool',
                tool: 'grep_chunks',
                status: 'interrupted',
                summary: 'Interrupted before result',
              },
            ],
          },
        })}
        chatId="chat-1"
        sessionId="session-1"
        userId="user-1"
        reference={{ chunks: [], doc_aggs: [], total: 0 }}
        canSend
      />,
    );

    expect(screen.getByTestId('process-step-t-int')).toHaveTextContent(
      'chat.turn.interrupted',
    );
  });
});

describe('ChatWorkingBar', () => {
  it('shows the active tool while running, switches to writing when answer streams, and hides when done', () => {
    const { rerender } = render(
      <ChatWorkingBar item={makeTurnMessage()} loading />,
    );

    expect(screen.getByTestId('chat-working-bar')).toHaveTextContent(
      'chat.turn.toolGrepChunks',
    );

    rerender(
      <ChatWorkingBar
        item={makeTurnMessage({
          content: 'Streaming answer text',
          turn_view: {
            version: 1,
            turn_id: 'turn-1',
            phase: 'running',
            blocks: [
              {
                block_id: 't1',
                attempt_id: 'a1',
                kind: 'tool',
                tool: 'grep_chunks',
                status: 'completed',
              },
            ],
          },
        })}
        loading
      />,
    );

    expect(screen.getByTestId('chat-working-bar')).toHaveTextContent(
      'chat.turn.writing',
    );

    rerender(
      <ChatWorkingBar
        item={makeTurnMessage({
          content: 'Done',
          phase: 'completed',
        })}
        loading={false}
      />,
    );

    expect(screen.queryByTestId('chat-working-bar')).not.toBeInTheDocument();
  });
});
