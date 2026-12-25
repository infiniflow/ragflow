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
import { act, fireEvent, render, screen } from '@testing-library/react';
import { ChatTimelineRail, extractTimelineTurns } from './chat-timeline-rail';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

function makeTranscript() {
  return [
    { id: 'p0', role: MessageType.Assistant, content: 'Hello!' },
    { id: 'q1', role: MessageType.User, content: 'First question about LB1' },
    { id: 'q1', role: MessageType.Assistant, content: 'Answer 1' },
    { id: 'q2', role: MessageType.User, content: 'Second question about LB99' },
    {
      id: 'q2',
      role: MessageType.Assistant,
      content: 'Failed reply',
      phase: 'failed' as const,
    },
    { id: 'q3', role: MessageType.User, content: 'Third live question' },
    { id: 'q3', role: MessageType.Assistant, content: '' },
  ];
}

describe('ChatTimelineRail', () => {
  it('hides when fewer than 2 user turns exist', () => {
    const { container } = render(
      <ChatTimelineRail
        messages={[
          { id: 'p0', role: MessageType.Assistant, content: 'Hi' },
          { id: 'q1', role: MessageType.User, content: 'Only one question' },
        ]}
        containerRef={{ current: null }}
        isStreaming={false}
        onJumpToMessage={jest.fn()}
        onJumpToBottom={jest.fn()}
      />,
    );

    expect(container.firstChild).toBeNull();
  });

  it('extracts turns with live, error, and stable clientKey flags accurately', () => {
    const transcript = makeTranscript();
    (transcript[5] as { clientKey?: string }).clientKey = 'client-q3';
    const turns = extractTimelineTurns(transcript, true);
    expect(turns).toEqual([
      {
        index: 0,
        messageIndex: 1,
        getAnswer: expect.any(Function),
        key: 'q1',
        preview: 'First question about LB1',
        isLive: false,
        hasError: false,
      },
      {
        index: 1,
        messageIndex: 3,
        getAnswer: expect.any(Function),
        key: 'q2',
        preview: 'Second question about LB99',
        isLive: false,
        hasError: true,
      },
      {
        index: 2,
        messageIndex: 5,
        getAnswer: expect.any(Function),
        key: 'client-q3',
        preview: 'Third live question',
        isLive: true,
        hasError: false,
      },
    ]);
  });

  it('jumps to the clicked user turn and supports top/latest shortcuts', () => {
    const onJumpToMessage = jest.fn();
    const onJumpToBottom = jest.fn();

    render(
      <ChatTimelineRail
        messages={makeTranscript()}
        containerRef={{ current: null }}
        isStreaming={false}
        onJumpToMessage={onJumpToMessage}
        onJumpToBottom={onJumpToBottom}
      />,
    );

    fireEvent.mouseEnter(screen.getByTestId('chat-timeline-tick-1'));
    fireEvent.click(screen.getByTestId('chat-timeline-item-1'));
    expect(onJumpToMessage).toHaveBeenCalledWith(3, 'q2');

    fireEvent.click(screen.getByTestId('chat-timeline-tick-2'));
    expect(onJumpToMessage).toHaveBeenCalledWith(5, 'q3');

    fireEvent.click(screen.getByLabelText('chat.turn.jumpToTop'));
    expect(onJumpToMessage).toHaveBeenCalledWith(1, 'q1');

    fireEvent.click(screen.getByLabelText('chat.turn.jumpToBottom'));
    expect(onJumpToBottom).toHaveBeenCalledTimes(1);
  });

  it('only opens the popover when hovering the tick rail, not the hidden panel area', () => {
    render(
      <ChatTimelineRail
        messages={makeTranscript()}
        containerRef={{ current: null }}
        isStreaming={false}
        onJumpToMessage={jest.fn()}
        onJumpToBottom={jest.fn()}
      />,
    );

    const panel = screen.getByTestId('chat-timeline-panel');
    const ticks = screen.getByTestId('chat-timeline-ticks');

    expect(panel).toHaveAttribute('aria-hidden', 'true');
    expect(panel.className).toContain('pointer-events-none');

    // Hovering the invisible panel region while closed must NOT open it.
    fireEvent.mouseEnter(panel);
    expect(panel).toHaveAttribute('aria-hidden', 'true');

    // Hovering the tick rail opens the panel.
    fireEvent.mouseEnter(ticks);
    expect(panel).toHaveAttribute('aria-hidden', 'false');
    expect(panel.className).toContain('pointer-events-auto');
  });

  it('filters questions by keyword, jumps on Enter, and clears search cleanly', () => {
    const onJumpToMessage = jest.fn();
    render(
      <ChatTimelineRail
        messages={makeTranscript()}
        containerRef={{ current: null }}
        isStreaming={false}
        onJumpToMessage={onJumpToMessage}
        onJumpToBottom={jest.fn()}
      />,
    );

    fireEvent.click(screen.getByTestId('chat-timeline-open-search'));
    const searchInput = screen.getByTestId('chat-timeline-search');
    fireEvent.focus(searchInput);
    fireEvent.change(searchInput, { target: { value: 'lb99' } });

    expect(screen.getByTestId('chat-timeline-count')).toHaveTextContent('1/3');
    expect(
      screen.queryByTestId('chat-timeline-item-0'),
    ).not.toBeInTheDocument();
    expect(screen.getByTestId('chat-timeline-item-1')).toBeInTheDocument();

    // IME composition Enter must not jump prematurely.
    fireEvent.keyDown(searchInput, { key: 'Enter', isComposing: true });
    expect(onJumpToMessage).not.toHaveBeenCalled();

    // Pressing Enter jumps to the first matching turn.
    fireEvent.keyDown(searchInput, { key: 'Enter' });
    expect(onJumpToMessage).toHaveBeenCalledWith(3, 'q2');

    expect(screen.queryByTestId('chat-timeline-search')).toBeNull();
    fireEvent.click(screen.getByTestId('chat-timeline-open-search'));
    const reopened = screen.getByTestId('chat-timeline-search');
    fireEvent.change(reopened, { target: { value: 'does-not-exist' } });
    expect(screen.getByTestId('chat-timeline-count')).toHaveTextContent('0/3');
    expect(screen.getByTestId('chat-timeline-empty')).toBeInTheDocument();

    // Clear restores all turns.
    fireEvent.click(screen.getByTestId('chat-timeline-search-clear'));
    expect(screen.getByTestId('chat-timeline-count')).toHaveTextContent('3');
    expect(screen.getByTestId('chat-timeline-item-0')).toBeInTheDocument();
  });

  it.each(['02', '#2'])('highlights numeric search matches for %s', (query) => {
    render(
      <ChatTimelineRail
        messages={makeTranscript()}
        containerRef={{ current: null }}
        isStreaming={false}
        onJumpToMessage={jest.fn()}
        onJumpToBottom={jest.fn()}
      />,
    );

    fireEvent.click(screen.getByTestId('chat-timeline-open-search'));
    const searchInput = screen.getByTestId('chat-timeline-search');
    fireEvent.focus(searchInput);
    fireEvent.change(searchInput, { target: { value: query } });

    expect(screen.getByTestId('chat-timeline-count')).toHaveTextContent('1/3');
    expect(
      screen.getByTestId('chat-timeline-item-1').querySelector('mark'),
    ).toBeInTheDocument();
  });

  it('does not re-bind the scroll listener on streaming text updates', () => {
    const container = document.createElement('div');
    const addSpy = jest.spyOn(container, 'addEventListener');
    const containerRef = { current: container };
    const initial = makeTranscript();

    const { rerender } = render(
      <ChatTimelineRail
        messages={initial}
        containerRef={containerRef}
        isStreaming
        onJumpToMessage={jest.fn()}
        onJumpToBottom={jest.fn()}
      />,
    );

    const scrollCallsBefore = addSpy.mock.calls.filter(
      ([type]) => type === 'scroll',
    ).length;
    expect(scrollCallsBefore).toBe(1);

    // Simulate 60ms streaming flush updating the trailing assistant text.
    const next = initial.map((msg, idx) =>
      idx === initial.length - 1
        ? { ...msg, content: 'Streaming text...' }
        : msg,
    );
    rerender(
      <ChatTimelineRail
        messages={next}
        containerRef={containerRef}
        isStreaming
        onJumpToMessage={jest.fn()}
        onJumpToBottom={jest.fn()}
      />,
    );

    const scrollCallsAfter = addSpy.mock.calls.filter(
      ([type]) => type === 'scroll',
    ).length;
    expect(scrollCallsAfter).toBe(1);
  });

  it('keeps the popover open when keyboard focus moves from tick rail into panel buttons', () => {
    jest.useFakeTimers();
    try {
      render(
        <ChatTimelineRail
          messages={makeTranscript()}
          containerRef={{ current: null }}
          isStreaming={false}
          onJumpToMessage={jest.fn()}
          onJumpToBottom={jest.fn()}
        />,
      );

      const panel = screen.getByTestId('chat-timeline-panel');
      const tick = screen.getByTestId('chat-timeline-tick-0');
      fireEvent.focus(tick);
      const item = screen.getByTestId('chat-timeline-item-0');
      expect(panel).toHaveAttribute('aria-hidden', 'false');

      // Moving keyboard focus from tick into panel button must cancel close timer.
      fireEvent.blur(tick);
      fireEvent.focus(item);
      jest.advanceTimersByTime(250);

      expect(panel).toHaveAttribute('aria-hidden', 'false');
    } finally {
      jest.useRealTimers();
    }
  });

  it('stays open on mouseLeave while keyboard focus remains inside the panel', () => {
    jest.useFakeTimers();
    try {
      render(
        <ChatTimelineRail
          messages={makeTranscript()}
          containerRef={{ current: null }}
          isStreaming={false}
          onJumpToMessage={jest.fn()}
          onJumpToBottom={jest.fn()}
        />,
      );

      const panel = screen.getByTestId('chat-timeline-panel');
      fireEvent.mouseEnter(screen.getByTestId('chat-timeline-tick-0'));
      const item = screen.getByTestId('chat-timeline-item-0');

      act(() => {
        item.focus();
      });
      expect(panel).toHaveAttribute('aria-hidden', 'false');

      fireEvent.mouseLeave(panel);
      act(() => {
        jest.advanceTimersByTime(250);
      });

      expect(panel).toHaveAttribute('aria-hidden', 'false');
    } finally {
      jest.useRealTimers();
    }
  });

  it('renders the tick rail before the panel in DOM order for natural Tab navigation', () => {
    render(
      <ChatTimelineRail
        messages={makeTranscript()}
        containerRef={{ current: null }}
        isStreaming={false}
        onJumpToMessage={jest.fn()}
        onJumpToBottom={jest.fn()}
      />,
    );

    const ticks = screen.getByTestId('chat-timeline-ticks');
    const panel = screen.getByTestId('chat-timeline-panel');
    expect(
      ticks.compareDocumentPosition(panel) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });
  it('previews nearby answers independently of the reading position and skips reasoning', () => {
    const messages = makeTranscript();
    messages[6].content =
      '<think>private</think><retrieving>tools</retrieving>Final answer';
    const onJumpToMessage = jest.fn();
    render(
      <ChatTimelineRail
        messages={messages}
        containerRef={{ current: null }}
        isStreaming={false}
        onJumpToMessage={onJumpToMessage}
        onJumpToBottom={jest.fn()}
      />,
    );
    fireEvent.mouseEnter(screen.getByTestId('chat-timeline-tick-2'));
    expect(screen.getByTestId('chat-timeline-tick-0')).toHaveAttribute(
      'aria-current',
      'true',
    );
    expect(screen.getByTestId('chat-timeline-item-2')).toHaveTextContent(
      'Final answer',
    );
    expect(screen.getByTestId('chat-timeline-panel')).not.toHaveTextContent(
      /private|tools|Answer 1/,
    );
    expect(screen.queryByRole('textbox')).toBeNull();
    fireEvent.mouseEnter(screen.getByTestId('chat-timeline-tick-0'));
    expect(screen.getByTestId('chat-timeline-item-0')).toHaveTextContent(
      'Answer 1',
    );
    expect(onJumpToMessage).not.toHaveBeenCalled();
  });

  it('wraps search selection without moving the transcript until Enter', () => {
    const onJumpToMessage = jest.fn();
    render(
      <ChatTimelineRail
        messages={makeTranscript()}
        containerRef={{ current: null }}
        isStreaming={false}
        onJumpToMessage={onJumpToMessage}
        onJumpToBottom={jest.fn()}
      />,
    );
    fireEvent.click(screen.getByTestId('chat-timeline-open-search'));
    const input = screen.getByRole('textbox');
    expect(input).toHaveFocus();
    fireEvent.change(input, { target: { value: 'LB' } });
    fireEvent.keyDown(input, { key: 'ArrowUp' });
    expect(onJumpToMessage).not.toHaveBeenCalled();
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(onJumpToMessage).toHaveBeenCalledWith(3, 'q2');
  });

  it('limits ticks and preview rows but keeps all turns searchable', () => {
    const messages = Array.from({ length: 100 }, (_, i) => ({
      role: MessageType.User,
      id: String(i),
      content: 'Question ' + i,
    }));
    render(
      <ChatTimelineRail
        messages={messages}
        containerRef={{ current: null }}
        isStreaming={false}
        onJumpToMessage={jest.fn()}
        onJumpToBottom={jest.fn()}
      />,
    );
    expect(screen.getAllByTestId(/^chat-timeline-tick-/)).toHaveLength(15);
    fireEvent.mouseEnter(screen.getByTestId('chat-timeline-tick-7'));
    expect(screen.getAllByTestId(/^chat-timeline-item-/)).toHaveLength(7);
    fireEvent.click(screen.getByTestId('chat-timeline-open-search'));
    fireEvent.change(screen.getByRole('textbox'), {
      target: { value: '#100' },
    });
    expect(screen.getByTestId('chat-timeline-item-99')).toBeInTheDocument();
  });

  it('shows the final answer only after streaming ends and refreshes corrected answers', () => {
    const props = {
      containerRef: { current: null },
      onJumpToMessage: jest.fn(),
      onJumpToBottom: jest.fn(),
    };
    const messages = makeTranscript();
    messages[6].content = 'Partial';
    const { rerender } = render(
      <ChatTimelineRail {...props} messages={messages} isStreaming />,
    );
    fireEvent.mouseEnter(screen.getByTestId('chat-timeline-tick-2'));
    const item = screen.getByTestId('chat-timeline-item-2');
    expect(item).not.toHaveTextContent('Partial');
    const update = (content: string) =>
      messages.map((message, index) =>
        index === 6 ? { ...message, content } : message,
      );
    rerender(
      <ChatTimelineRail
        {...props}
        messages={update('Final')}
        isStreaming={false}
      />,
    );
    expect(item).toHaveTextContent('Final');
    rerender(
      <ChatTimelineRail
        {...props}
        messages={update('Corrected')}
        isStreaming={false}
      />,
    );
    expect(item).toHaveTextContent('Corrected');
  });

  it('clears search and returns focus to its trigger on consecutive Escape presses', () => {
    render(
      <ChatTimelineRail
        messages={makeTranscript()}
        containerRef={{ current: null }}
        isStreaming={false}
        onJumpToMessage={jest.fn()}
        onJumpToBottom={jest.fn()}
      />,
    );
    const trigger = screen.getByTestId('chat-timeline-open-search');
    fireEvent.click(trigger);
    const input = screen.getByRole('textbox');
    fireEvent.change(input, { target: { value: 'LB' } });
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(input).toHaveValue('');
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(screen.queryByRole('textbox')).toBeNull();
    expect(trigger).toHaveFocus();
  });

  function renderTimeline(messages = makeTranscript()) {
    const onJumpToMessage = jest.fn();
    render(
      <ChatTimelineRail
        messages={messages}
        containerRef={{ current: null }}
        isStreaming={false}
        onJumpToMessage={onJumpToMessage}
        onJumpToBottom={jest.fn()}
      />,
    );
    return onJumpToMessage;
  }

  it('matches #2 exactly and keeps the full search list bounded', () => {
    const height = jest
      .spyOn(HTMLElement.prototype, 'offsetHeight', 'get')
      .mockReturnValue(32);
    try {
      const messages = Array.from({ length: 160 }, (_, i) => ({
        role: MessageType.User,
        id: String(i),
        content: 'Question ' + i,
      }));
      const jump = renderTimeline(messages);
      fireEvent.click(screen.getByTestId('chat-timeline-open-search'));
      const input = screen.getByRole('textbox');
      expect(screen.getAllByTestId(/^chat-timeline-item-/).length).toBeLessThan(
        50,
      );
      fireEvent.change(input, { target: { value: '#2' } });
      expect(screen.getByTestId('chat-timeline-count')).toHaveTextContent(
        '1/160',
      );
      fireEvent.keyDown(input, { key: 'Enter' });
      expect(jump).toHaveBeenCalledWith(1, '1');
    } finally {
      height.mockRestore();
    }
  });

  it('finds distant answer matches, hides reasoning and highlights the matching snippet', () => {
    const messages = makeTranscript();
    messages[2].content =
      '<think>hiddenword</think><retrieving>hiddenword</retrieving>' +
      '说明'.repeat(200) +
      '**AG-735** [ID:0]';
    messages[4].content = '另一个 AG-735';
    const jump = renderTimeline(messages);
    fireEvent.click(screen.getByTestId('chat-timeline-open-search'));
    const input = screen.getByRole('textbox');
    fireEvent.change(input, { target: { value: 'hiddenword' } });
    expect(screen.getByTestId('chat-timeline-empty')).toBeInTheDocument();
    fireEvent.change(input, { target: { value: 'ag-735' } });
    expect(screen.getByTestId('chat-timeline-count')).toHaveTextContent('2/3');
    for (const index of [0, 1])
      expect(
        screen.getByTestId('chat-timeline-item-' + index).querySelector('mark'),
      ).toHaveTextContent('AG-735');
    expect(screen.getByTestId('chat-timeline-item-0')).not.toHaveTextContent(
      /\*\*|ID:0|hiddenword/,
    );
    fireEvent.keyDown(input, { key: 'ArrowDown' });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(jump).toHaveBeenCalledWith(3, 'q2');
  });

  it('converts Markdown to readable text without losing table data or identifiers', () => {
    const messages = makeTranscript();
    messages[2].content =
      '## **型号**\n| 材料 | 数量 |\n| --- | ---: |\n| [电缆](https://example.com) | 1.2 |\n![图](file.png) [ID:33]\n```go\nline_id_1\n```';
    renderTimeline(messages);
    fireEvent.mouseEnter(screen.getByTestId('chat-timeline-tick-0'));
    const row = screen.getByTestId('chat-timeline-item-0');
    expect(row).toHaveTextContent(/型号.*材料.*数量.*电缆.*1\.2.*line_id_1/);
    expect(row).not.toHaveTextContent(
      /##|\*\*|---|\||file.png|https:|ID:33|```/,
    );
  });

  it('browses beyond the tick window by wheel and leaves the transcript untouched until selection', () => {
    const messages = Array.from({ length: 60 }, (_, i) => ({
      role: MessageType.User,
      id: String(i),
      content: 'Question ' + i,
    }));
    const jump = renderTimeline(messages);
    const ticks = screen.getByTestId('chat-timeline-ticks');
    fireEvent.mouseEnter(screen.getByTestId('chat-timeline-tick-14'));
    expect(fireEvent.wheel(ticks, { deltaY: 100 })).toBe(false);
    const panel = screen.getByTestId('chat-timeline-panel');
    expect(panel).toHaveTextContent('16/60');
    fireEvent.wheel(panel, { deltaY: 100 });
    expect(panel).toHaveTextContent('17/60');
    fireEvent.wheel(panel, { deltaY: -100 });
    expect(panel).toHaveTextContent('16/60');
    expect(screen.getByTestId('chat-timeline-tick-15')).toBeInTheDocument();
    expect(jump).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId('chat-timeline-item-15'));
    expect(jump).toHaveBeenCalledWith(15, '15');
  });

  it('accumulates trackpad movement, preserves zoom and resets the window on leave', () => {
    jest.useFakeTimers();
    try {
      const messages = Array.from({ length: 60 }, (_, i) => ({
        role: MessageType.User,
        id: String(i),
        content: 'Question ' + i,
      }));
      renderTimeline(messages);
      const ticks = screen.getByTestId('chat-timeline-ticks');
      fireEvent.mouseEnter(screen.getByTestId('chat-timeline-tick-14'));
      expect(fireEvent.wheel(ticks, { deltaY: 120, ctrlKey: true })).toBe(true);
      fireEvent.wheel(ticks, { deltaY: 20 });
      expect(screen.getByTestId('chat-timeline-panel')).toHaveTextContent(
        '15/60',
      );
      fireEvent.wheel(ticks, { deltaY: 20 });
      expect(screen.getByTestId('chat-timeline-panel')).toHaveTextContent(
        '16/60',
      );
      fireEvent.mouseLeave(ticks);
      act(() => {
        jest.advanceTimersByTime(200);
      });
      expect(screen.getByTestId('chat-timeline-panel')).toHaveAttribute(
        'aria-hidden',
        'true',
      );
      expect(screen.getByTestId('chat-timeline-tick-0')).toHaveAttribute(
        'aria-current',
        'true',
      );
    } finally {
      jest.useRealTimers();
    }
  });
  it.each([
    [9, 3, 100, 4],
    [81, 3, -100, 2],
  ])(
    'commits the wheel preview under a stationary pointer with %i turns',
    (count, idx, deltaY, target) => {
      const messages = Array.from({ length: count }, (_, i) => ({
        id: String(i),
        role: MessageType.User,
        content: 'Question ' + i,
      }));
      const jump = renderTimeline(messages);
      const tick = screen.getByTestId('chat-timeline-tick-' + idx);
      fireEvent.mouseEnter(tick);
      fireEvent.wheel(tick, { deltaY });
      expect(screen.getByTestId('chat-timeline-panel')).toHaveTextContent(
        target + 1 + '/' + count,
      );
      fireEvent.mouseDown(tick);
      fireEvent.click(tick, { detail: 1 });
      expect(jump).toHaveBeenCalledWith(target, String(target));
    },
  );

  it('closes a fresh hover preview after Escape restores keyboard focus to search', () => {
    jest.useFakeTimers();
    try {
      renderTimeline();
      const trigger = screen.getByTestId('chat-timeline-open-search');
      fireEvent.click(trigger);
      fireEvent.keyDown(screen.getByRole('textbox'), { key: 'Escape' });
      expect(trigger).toHaveFocus();
      const tick = screen.getByTestId('chat-timeline-tick-1');
      fireEvent.mouseEnter(tick);
      fireEvent.mouseLeave(tick);
      act(() => {
        jest.advanceTimersByTime(200);
      });
      expect(screen.getByTestId('chat-timeline-panel')).toHaveAttribute(
        'aria-hidden',
        'true',
      );
    } finally {
      jest.useRealTimers();
    }
  });

  it('preserves literal operators and highlights source offsets after Unicode case folding', () => {
    const messages = makeTranscript();
    messages[2].content = 'İPhone x**2 + y**2 and `~~value~~`';
    renderTimeline(messages);
    fireEvent.click(screen.getByTestId('chat-timeline-open-search'));
    const input = screen.getByRole('textbox');
    for (const term of ['Phone', 'x**2', 'y**2', '~~value~~']) {
      fireEvent.change(input, { target: { value: term } });
      expect(
        screen.getByTestId('chat-timeline-item-0').querySelector('mark')
          ?.textContent,
      ).toBe(term);
    }
    fireEvent.change(input, { target: { value: 'x2' } });
    expect(screen.getByTestId('chat-timeline-empty')).toBeInTheDocument();
  });

  it('tracks structured reply semantics even when only turn_view_version changes', () => {
    const messages = makeTranscript();
    messages[2].content = '<think>literal</think>';
    const props = {
      containerRef: { current: null },
      isStreaming: false,
      onJumpToMessage: jest.fn(),
      onJumpToBottom: jest.fn(),
    };
    const { rerender } = render(
      <ChatTimelineRail {...props} messages={messages} />,
    );
    fireEvent.click(screen.getByTestId('chat-timeline-open-search'));
    fireEvent.change(screen.getByRole('textbox'), {
      target: { value: 'literal' },
    });
    expect(screen.getByTestId('chat-timeline-empty')).toBeInTheDocument();
    rerender(
      <ChatTimelineRail
        {...props}
        messages={messages.map((m, i) =>
          i === 2 ? { ...m, turn_view_version: 1 } : m,
        )}
      />,
    );
    expect(screen.getByTestId('chat-timeline-item-0')).toHaveTextContent(
      '<think>literal</think>',
    );
  });

  it('announces keyboard selection independently of the current reading position', () => {
    renderTimeline();
    fireEvent.click(screen.getByTestId('chat-timeline-open-search'));
    fireEvent.keyDown(screen.getByRole('textbox'), { key: 'ArrowDown' });
    expect(screen.getByRole('status')).toHaveTextContent('Second question');
    expect(screen.getByTestId('chat-timeline-item-0')).toHaveAttribute(
      'aria-current',
      'true',
    );
  });

  it('keeps only the expanded question when the transcript is very short', () => {
    const container = document.createElement('div');
    Object.defineProperty(container, 'clientHeight', { value: 136 });
    render(
      <ChatTimelineRail
        messages={makeTranscript()}
        containerRef={{ current: container }}
        isStreaming={false}
        onJumpToMessage={jest.fn()}
        onJumpToBottom={jest.fn()}
      />,
    );
    const tick = screen.getByTestId('chat-timeline-tick-0');
    fireEvent.mouseEnter(tick);
    fireEvent.wheel(tick, { deltaY: 100 });
    expect(screen.getAllByTestId(/^chat-timeline-item-/)).toHaveLength(1);
    expect(screen.getByTestId('chat-timeline-item-1')).toHaveTextContent(
      'Failed reply',
    );
  });
});
