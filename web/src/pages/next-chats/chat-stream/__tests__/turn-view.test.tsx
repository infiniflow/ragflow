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
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ChatMessageRow } from '../../chat/chat-box/chat-message-row';
import { useChatStreamStore } from '../store';
import { ChatTurnView } from '../turn-view';
import { ChatWorkingBar } from '../working-bar';

jest.mock('@/components/message-item', () => ({
  __esModule: true,
  default: ({ processView }: { processView: React.ReactNode }) => processView,
}));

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
const TurnProps = {
  chatId: 'c1',
  sessionId: 's1',
  userId: 'u1',
  reference: EmptyRef,
  canSend: true,
};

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

  it('stays open while streaming an answer and collapses when the turn finishes', () => {
    const { rerender } = render(
      <ChatTurnView item={makeTurnMessage()} {...TurnProps} live />,
    );

    const activity = screen.getByTestId('chat-turn-activity');
    const toggleBtn = activity.querySelector('button[aria-expanded]');
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'true');

    rerender(
      <ChatTurnView
        item={makeTurnMessage({ content: 'No LB99 record found.' })}
        {...TurnProps}
        live
      />,
    );
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'true');

    rerender(
      <ChatTurnView
        item={makeTurnMessage({
          content: 'No LB99 record found.',
          phase: 'completed',
        })}
        {...TurnProps}
        live={false}
      />,
    );
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'false');
  });

  it('follows the active stream or recovery poll even if the last phase is stale', () => {
    const row = {
      ...TurnProps,
      message: makeTurnMessage(),
      index: 1,
      isLast: true,
      showProcessView: true,
      showLikeButton: false,
      highlighted: false,
    };
    const { rerender } = render(
      <ChatMessageRow {...row} isLiveAnswer sendLoading />,
    );
    const toggle = screen
      .getByTestId('chat-turn-activity')
      .querySelector('button');
    expect(toggle).toHaveAttribute('aria-expanded', 'true');

    const disconnected = { ...row, isLiveAnswer: false, sendLoading: false };
    rerender(<ChatMessageRow {...disconnected} />);
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    rerender(<ChatMessageRow {...disconnected} isRestoringTurn />);
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
    rerender(
      <ChatMessageRow
        {...disconnected}
        isRestoringTurn
        message={makeTurnMessage({ phase: 'completed' })}
      />,
    );
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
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
        {...TurnProps}
        live
      />,
    );

    const preview = screen
      .getByTestId('process-step-r1')
      .querySelector('.max-h-28');
    expect(preview).toBeInstanceOf(HTMLDivElement);
    if (!(preview instanceof HTMLDivElement)) return;

    const toggle = screen
      .getByTestId('process-step-r1')
      .querySelector('button')!;
    fireEvent.click(toggle);
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
    expect(preview).toHaveClass('max-h-28', 'overflow-y-auto');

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
        {...TurnProps}
        live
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
        {...TurnProps}
        live
      />,
    );

    const toggleBtn = screen
      .getByTestId('chat-turn-activity')
      .querySelector('button[aria-expanded]') as HTMLButtonElement;
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'true');
    fireEvent.click(toggleBtn);
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'false');

    rerender(<ChatTurnView item={makeTurnMessage()} {...TurnProps} live />);
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'false');

    fireEvent.click(toggleBtn);
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'true');

    // Turn completes -> stays open because user explicitly expanded it.
    rerender(
      <ChatTurnView
        item={makeTurnMessage({
          content: 'Final answer',
          phase: 'completed',
        })}
        {...TurnProps}
        live={false}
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
        {...TurnProps}
        live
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
        {...TurnProps}
        live
      />,
    );

    expect(stepToggle('r1')).toHaveAttribute('aria-expanded', 'false');
    expect(stepToggle('t1')).toHaveAttribute('aria-expanded', 'true');

    const preview = screen.getByText('Analyzing table structure').parentElement;
    expect(preview).toHaveClass('max-h-28', 'overflow-y-auto');
    fireEvent.click(stepToggle('r1'));
    expect(preview).not.toHaveClass('max-h-28');
    fireEvent.click(stepToggle('r1'));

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
        {...TurnProps}
        live
      />,
    );

    expect(stepToggle('r1')).toHaveAttribute('aria-expanded', 'false');
    expect(stepToggle('t1')).toHaveAttribute('aria-expanded', 'false');
    expect(stepToggle('t2')).toHaveAttribute('aria-expanded', 'true');
  });

  it('expands only the latest tool step after an intermediate answer', () => {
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

    render(<ChatTurnView item={item} {...TurnProps} live />);

    const turnToggle = screen
      .getByTestId('chat-turn-activity')
      .querySelector('button');
    expect(turnToggle).toHaveAttribute('aria-expanded', 'true');

    const stepToggle = (id: string) =>
      screen.getByTestId(`process-step-${id}`).querySelector('button');
    expect(stepToggle('t1')).toHaveAttribute('aria-expanded', 'false');
    expect(stepToggle('t2')).toHaveAttribute('aria-expanded', 'true');
  });

  it('stays open when a follow-up tool archives an intermediate answer', () => {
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
        {...TurnProps}
        live
      />,
    );

    const getTurnToggle = () =>
      screen.getByTestId('chat-turn-activity').querySelector('button');
    expect(getTurnToggle()).toHaveAttribute('aria-expanded', 'true');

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
        {...TurnProps}
        live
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
        {...TurnProps}
        sessionId="session-1"
        live={false}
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
        {...TurnProps}
        live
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
