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
        turnNumber: 1,
        messageIndex: 1,
        id: 'q1',
        key: 'q1',
        preview: 'First question about LB1',
        isLive: false,
        hasError: false,
      },
      {
        turnNumber: 2,
        messageIndex: 3,
        id: 'q2',
        key: 'q2',
        preview: 'Second question about LB99',
        isLive: false,
        hasError: true,
      },
      {
        turnNumber: 3,
        messageIndex: 5,
        id: 'q3',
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

    // Non-matching query displays empty state.
    fireEvent.change(searchInput, { target: { value: 'does-not-exist' } });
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
      const item = screen.getByTestId('chat-timeline-item-0');

      fireEvent.focus(tick);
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
});
