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
import { act, render, screen } from '@testing-library/react';
import { ChatWorkingBar } from '../working-bar';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

describe('ChatWorkingBar', () => {
  it('renders nothing when the turn is completed and not loading', () => {
    const { container } = render(
      <ChatWorkingBar
        item={{
          id: 'm1',
          role: MessageType.Assistant,
          content: 'Done',
          phase: 'completed',
        }}
        loading={false}
      />,
    );

    expect(container.firstChild).toBeNull();
  });

  it('keeps the 100ms elapsed timer advancing across frequent 60ms server updates', () => {
    jest.useFakeTimers();
    try {
      const baseItem = {
        id: 'm1',
        role: MessageType.Assistant,
        content: '',
        phase: 'running' as const,
      };

      const { rerender } = render(
        <ChatWorkingBar
          item={{
            ...baseItem,
            turn_view: {
              version: 1,
              turn_id: 't1',
              phase: 'running',
              elapsed_ms: 0,
              blocks: [],
            },
          }}
          loading
        />,
      );

      expect(screen.getByTestId('chat-working-logo')).toHaveAttribute(
        'src',
        '/logo.svg',
      );

      // Simulate rapid 60ms SSE flushes with small elapsed_ms increments.
      act(() => {
        jest.advanceTimersByTime(60);
      });
      rerender(
        <ChatWorkingBar
          item={{
            ...baseItem,
            turn_view: {
              version: 1,
              turn_id: 't1',
              phase: 'running',
              elapsed_ms: 60,
              blocks: [],
            },
          }}
          loading
        />,
      );

      act(() => {
        jest.advanceTimersByTime(60);
      });
      rerender(
        <ChatWorkingBar
          item={{
            ...baseItem,
            turn_view: {
              version: 1,
              turn_id: 't1',
              phase: 'running',
              elapsed_ms: 120,
              blocks: [],
            },
          }}
          loading
        />,
      );

      act(() => {
        jest.advanceTimersByTime(200);
      });

      // Local timer must have ticked past 0.3s instead of being reset every 60ms.
      expect(screen.getByTestId('chat-working-bar')).toHaveTextContent('0.3s');
    } finally {
      jest.useRealTimers();
    }
  });

  it('displays the active running tool label and detail', () => {
    render(
      <ChatWorkingBar
        item={{
          id: 'm2',
          role: MessageType.Assistant,
          content: '',
          phase: 'running',
          turn_view: {
            version: 1,
            turn_id: 't2',
            phase: 'running',
            blocks: [
              {
                block_id: 'b1',
                attempt_id: 'a1',
                kind: 'tool',
                tool: 'grep_chunks',
                status: 'running',
                summary: 'query="LB99"',
              },
            ],
          },
        }}
        loading
      />,
    );

    const bar = screen.getByTestId('chat-working-bar');
    expect(bar).toHaveTextContent('chat.turn.toolGrepChunks');
    expect(bar).toHaveTextContent('query="LB99"');
    expect(bar).not.toHaveAttribute('aria-live');
    expect(screen.getByRole('status')).toHaveAttribute('aria-live', 'polite');
  });

  it('preserves elapsed timer baseline when unmounted and remounted mid-turn', () => {
    jest.useFakeTimers();
    try {
      const item = {
        id: 'm-remount',
        turn_id: 't-remount',
        role: MessageType.Assistant,
        content: '',
        phase: 'running' as const,
      };

      const { unmount } = render(<ChatWorkingBar item={item} loading />);
      act(() => {
        jest.advanceTimersByTime(1200);
      });
      expect(screen.getByTestId('chat-working-bar')).toHaveTextContent('1.2s');

      // Simulate scrolling away (virtualizer unmounts row) for 500ms, then returning.
      unmount();
      act(() => {
        jest.advanceTimersByTime(500);
      });

      render(<ChatWorkingBar item={item} loading />);
      act(() => {
        jest.advanceTimersByTime(100);
      });

      expect(screen.getByTestId('chat-working-bar')).toHaveTextContent('1.8s');
    } finally {
      jest.useRealTimers();
    }
  });

  it('keeps elapsed baseline steady when first SSE frame adds turn_id onto clientKey placeholder', () => {
    jest.useFakeTimers();
    try {
      const { rerender } = render(
        <ChatWorkingBar
          item={{
            id: 'local-1',
            clientKey: 'ck-1',
            role: MessageType.Assistant,
            content: '',
          }}
          loading
        />,
      );

      act(() => {
        jest.advanceTimersByTime(1200);
      });
      expect(screen.getByTestId('chat-working-bar')).toHaveTextContent('1.2s');

      // First native SSE frame arrives with server id + turn_id (elapsed_ms omitted / 0).
      rerender(
        <ChatWorkingBar
          item={{
            id: 'server-1',
            clientKey: 'ck-1',
            turn_id: 'turn-server-1',
            role: MessageType.Assistant,
            content: '',
            phase: 'running',
            turn_view: {
              version: 1,
              turn_id: 'turn-server-1',
              phase: 'running',
              blocks: [],
            },
          }}
          loading
        />,
      );

      act(() => {
        jest.advanceTimersByTime(200);
      });
      expect(screen.getByTestId('chat-working-bar')).toHaveTextContent('1.4s');
    } finally {
      jest.useRealTimers();
    }
  });

  it('uses the reasoning parser so fenced <think> examples stay writing and uppercase <THINK> shows thinking', () => {
    const { rerender } = render(
      <ChatWorkingBar
        item={{
          id: 'm-code',
          role: MessageType.Assistant,
          content: '```xml\n<think>\n```',
        }}
        loading
      />,
    );
    expect(screen.getByTestId('chat-working-bar')).toHaveTextContent(
      'chat.turn.writing',
    );

    rerender(
      <ChatWorkingBar
        item={{
          id: 'm-code',
          role: MessageType.Assistant,
          content: '<THINK>Inspecting records',
        }}
        loading
      />,
    );
    expect(screen.getByTestId('chat-working-bar')).toHaveTextContent(
      'chat.thinking',
    );
  });

  it('does not infer writing or thinking status from a restored user prompt', () => {
    const { rerender } = render(
      <ChatWorkingBar
        item={{
          id: 'u-restored',
          role: MessageType.User,
          content: 'Explain <think> tags',
          phase: 'running',
        }}
        loading={false}
      />,
    );

    expect(screen.getByTestId('chat-working-bar')).toHaveTextContent(
      'chat.turn.running',
    );

    rerender(
      <ChatWorkingBar
        item={{
          id: 'u-restored',
          role: MessageType.User,
          content: 'Explain <think> tags',
          phase: 'running',
          turn_view: {
            version: 1,
            turn_id: 't-restored',
            phase: 'running',
            blocks: [
              {
                block_id: 'b1',
                attempt_id: 'a1',
                kind: 'tool',
                tool: 'grep_chunks',
                status: 'running',
              },
            ],
          },
        }}
        loading={false}
      />,
    );

    expect(screen.getByTestId('chat-working-bar')).toHaveTextContent(
      'chat.turn.toolGrepChunks',
    );
  });
});
