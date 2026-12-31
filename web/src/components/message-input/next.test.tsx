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

import { fireEvent, render, screen } from '@testing-library/react';
import { NextMessageInput } from './next';

// This file uses jest.mock: keep imported bindings out of type positions because
// the esbuild-jest babel pass does not strip TypeScript from mock factories.
const mockOnPressEnter = jest.fn();
const mockOnInputChange = jest.fn();
const mockSetThinkingLevel = jest.fn();
let mockThinkingLevel = '0';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('@/hooks/use-thinking-level', () => ({
  ThinkingMode: { Naive: '0', Agentic: '5' },
  setThinkingLevel: (value: string) => mockSetThinkingLevel(value),
  useThinkingLevel: () => mockThinkingLevel,
}));

jest.mock('../ui/audio-button', () => ({
  AudioButton: () => <button data-testid="chat-detail-audio-toggle" />,
}));

type InputOverrides = {
  promptSuggestion?: string;
  onAcceptSuggestion?: () => void;
  onDismissSuggestion?: () => void;
  disabled?: boolean;
  value?: string;
  sendDisabled?: boolean;
  sendLoading?: boolean;
  allowQueue?: boolean;
  onSendQueued?: () => void;
  isUploading?: boolean;
  showUploadIcon?: boolean;
  showReasoning?: boolean;
  showInternet?: boolean;
};

function renderInput(overrides: InputOverrides = {}) {
  return render(
    <NextMessageInput
      disabled={false}
      value="Hello"
      sendDisabled={false}
      sendLoading={false}
      conversationId="conversation-1"
      onPressEnter={mockOnPressEnter}
      onInputChange={mockOnInputChange}
      {...overrides}
    />,
  );
}

function openAddMenu() {
  // Radix menus open reliably in jsdom through their keyboard trigger.
  fireEvent.keyDown(screen.getByTestId('chat-detail-add-menu'), {
    key: 'ArrowDown',
  });
}

beforeAll(() => {
  global.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  if (!Element.prototype.hasPointerCapture) {
    Element.prototype.hasPointerCapture = () => false;
  }
  if (!Element.prototype.scrollIntoView) {
    Element.prototype.scrollIntoView = () => {};
  }
});

beforeEach(() => {
  mockOnPressEnter.mockReset();
  mockOnInputChange.mockReset();
  mockSetThinkingLevel.mockReset();
  mockThinkingLevel = '0';
});

afterEach(() => {
  jest.restoreAllMocks();
});

describe('NextMessageInput', () => {
  it('previews a draft and accepts only explicit actions without sending', () => {
    const accept = jest.fn();
    const dismiss = jest.fn();
    renderInput({
      value: '',
      sendDisabled: true,
      promptSuggestion: 'Add a table',
      onAcceptSuggestion: accept,
      onDismissSuggestion: dismiss,
    });
    const input = screen.getByTestId('chat-textarea');
    expect(input).toHaveValue('');
    expect(screen.getByTestId('chat-textarea-placeholder')).toHaveTextContent(
      'Add a table',
    );
    fireEvent.keyDown(input, { key: 'Tab', shiftKey: true });
    fireEvent.keyDown(input, { key: 'ArrowRight', isComposing: true });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(accept).not.toHaveBeenCalled();
    fireEvent.keyDown(input, { key: 'Tab' });
    fireEvent.keyDown(input, { key: 'ArrowRight' });
    fireEvent.click(screen.getByText('Tab'));
    expect(accept).toHaveBeenCalledTimes(3);
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(dismiss).toHaveBeenCalledTimes(1);
    expect(mockOnPressEnter).not.toHaveBeenCalled();
  });
  it('leaves a pending or hidden suggestion alone on Escape', () => {
    const dismiss = jest.fn();
    renderInput({ value: '', onDismissSuggestion: dismiss });
    fireEvent.keyDown(screen.getByTestId('chat-textarea'), { key: 'Escape' });
    expect(dismiss).not.toHaveBeenCalled();
  });
  it('targets the queued head without submitting the draft or its IME input', () => {
    const onSendQueued = jest.fn();
    renderInput({ sendLoading: true, allowQueue: true, onSendQueued });
    const input = screen.getByTestId('chat-textarea');
    const combo = { key: 'Enter', ctrlKey: true, shiftKey: true };
    fireEvent.keyDown(input, { ...combo, isComposing: true });
    fireEvent.keyDown(input, { ...combo, repeat: true });
    fireEvent.keyDown(input, { key: 'Enter', shiftKey: true });
    expect(onSendQueued).not.toHaveBeenCalled();
    fireEvent.keyDown(input, combo);
    expect(onSendQueued).toHaveBeenCalledTimes(1);
    expect(mockOnPressEnter).not.toHaveBeenCalled();
    fireEvent.keyDown(input, { key: 'Enter', metaKey: true });
    expect(mockOnPressEnter).toHaveBeenCalledWith(
      expect.objectContaining({ immediate: true }),
    );
  });

  it('shows the upload and conditionally enabled web search actions', async () => {
    renderInput({ showInternet: true });
    openAddMenu();

    expect(await screen.findByTestId('chat-detail-attach')).toHaveTextContent(
      'chat.addPhotosAndFiles',
    );
    expect(screen.getByTestId('chat-detail-internet-toggle')).toHaveTextContent(
      'chat.webSearch',
    );
    expect(screen.getByTestId('chat-detail-internet-toggle')).toHaveAttribute(
      'role',
      'menuitem',
    );
    expect(
      screen.getByTestId('chat-detail-internet-toggle'),
    ).not.toHaveAttribute('aria-checked');
  });

  it('keeps web search available when file upload is hidden', async () => {
    renderInput({ showUploadIcon: false, showInternet: true });
    openAddMenu();

    expect(
      await screen.findByTestId('chat-detail-internet-toggle'),
    ).toBeInTheDocument();
    expect(screen.queryByTestId('chat-detail-attach')).not.toBeInTheDocument();
  });

  it('hides web search without changing upload visibility', async () => {
    renderInput({ showInternet: false });
    openAddMenu();

    expect(await screen.findByTestId('chat-detail-attach')).toBeInTheDocument();
    expect(
      screen.queryByTestId('chat-detail-internet-toggle'),
    ).not.toBeInTheDocument();
  });

  it('shows the web search indicator only while selected', async () => {
    renderInput({ showInternet: true });
    expect(
      screen.queryByTestId('chat-detail-internet-active'),
    ).not.toBeInTheDocument();

    openAddMenu();
    fireEvent.click(await screen.findByTestId('chat-detail-internet-toggle'));

    const indicator = await screen.findByTestId('chat-detail-internet-active');
    expect(indicator).toHaveTextContent('chat.webSearch');
    expect(indicator).toHaveClass('text-accent-primary');

    fireEvent.click(screen.getByTestId('chat-detail-internet-remove'));
    expect(
      screen.queryByTestId('chat-detail-internet-active'),
    ).not.toBeInTheDocument();
  });

  it('opens file selection from the upload menu item', async () => {
    const inputClick = jest
      .spyOn(HTMLInputElement.prototype, 'click')
      .mockImplementation(() => {});
    renderInput();
    openAddMenu();

    fireEvent.click(await screen.findByTestId('chat-detail-attach'));

    expect(inputClick).toHaveBeenCalledTimes(1);
  });

  it('submits the selected web search state with the message', async () => {
    renderInput({ showInternet: true });
    openAddMenu();
    fireEvent.click(await screen.findByTestId('chat-detail-internet-toggle'));

    expect(
      await screen.findByTestId('chat-detail-internet-active'),
    ).toBeInTheDocument();

    const sendButton = screen.getByTestId('chat-detail-send');
    expect(sendButton.querySelector('.lucide-arrow-up')).toBeInTheDocument();
    fireEvent.click(sendButton);

    expect(mockOnPressEnter).toHaveBeenCalledWith({
      enableThinking: '0',
      enableInternet: true,
    });
  });

  it('keeps the existing thinking options and selection behavior', async () => {
    renderInput({ showReasoning: true });

    fireEvent.click(screen.getByTestId('chat-detail-thinking-toggle'));
    expect(screen.getAllByText('chat.thinkingLevelNone')).not.toHaveLength(0);
    fireEvent.click(screen.getByText('chat.thinkingLevelAgentic'));

    expect(mockSetThinkingLevel).toHaveBeenCalledWith('5');
  });

  it('disables every composer action when the input is disabled', () => {
    renderInput({
      disabled: true,
      showReasoning: true,
      showInternet: true,
    });

    expect(screen.getByTestId('chat-detail-add-menu')).toBeDisabled();
    expect(screen.getByTestId('chat-detail-thinking-toggle')).toBeDisabled();
    expect(screen.getByTestId('chat-detail-audio-toggle')).toBeDisabled();
    expect(screen.getByTestId('chat-textarea')).toBeDisabled();
    expect(screen.getByTestId('chat-detail-send')).toBeDisabled();
  });

  it('reuses a single action button slot during streaming: Stop when empty, Queue Send when drafting', () => {
    const stopOutputMessage = jest.fn();
    const { rerender } = render(
      <NextMessageInput
        disabled={false}
        value=""
        sendDisabled={false}
        sendLoading
        allowQueue
        conversationId="conversation-1"
        onPressEnter={mockOnPressEnter}
        onInputChange={mockOnInputChange}
        stopOutputMessage={stopOutputMessage}
      />,
    );

    // Empty input while streaming -> only Stop button, no second Send button.
    expect(screen.getByTestId('chat-stream-status')).toBeInTheDocument();
    expect(screen.queryByTestId('chat-detail-send')).not.toBeInTheDocument();

    // Typing a follow-up morphs the single button into Queue Send.
    rerender(
      <NextMessageInput
        disabled={false}
        value="Follow-up question"
        sendDisabled={false}
        sendLoading
        allowQueue
        conversationId="conversation-1"
        onPressEnter={mockOnPressEnter}
        onInputChange={mockOnInputChange}
        stopOutputMessage={stopOutputMessage}
      />,
    );

    expect(screen.queryByTestId('chat-stream-status')).not.toBeInTheDocument();
    const queueSend = screen.getByTestId('chat-detail-send');
    expect(queueSend).toBeEnabled();
    fireEvent.click(queueSend);
    expect(mockOnPressEnter).toHaveBeenCalledTimes(1);

    // Pressing Escape while drafting still allows stopping the active stream.
    fireEvent.keyDown(screen.getByTestId('chat-textarea'), { key: 'Escape' });
    expect(stopOutputMessage).toHaveBeenCalledTimes(1);

    // If queueing is temporarily blocked (e.g. uploading or sendDisabled),
    // fall back to showing the clickable Stop button instead of a disabled Send button.
    rerender(
      <NextMessageInput
        disabled={false}
        value="Follow-up question"
        sendDisabled={false}
        isUploading
        sendLoading
        allowQueue
        conversationId="conversation-1"
        onPressEnter={mockOnPressEnter}
        onInputChange={mockOnInputChange}
        stopOutputMessage={stopOutputMessage}
      />,
    );

    const fallbackStop = screen.getByTestId('chat-stream-status');
    expect(fallbackStop).toBeEnabled();
    fireEvent.click(fallbackStop);
    expect(stopOutputMessage).toHaveBeenCalledTimes(2);
  });

  it('keeps textarea focusable as read-only while busy without queue/draft so Escape can stop generation', () => {
    const stopOutputMessage = jest.fn();
    render(
      <NextMessageInput
        disabled={false}
        value=""
        sendDisabled={false}
        sendLoading
        conversationId="conversation-1"
        onPressEnter={mockOnPressEnter}
        onInputChange={mockOnInputChange}
        stopOutputMessage={stopOutputMessage}
      />,
    );

    const textarea = screen.getByTestId('chat-textarea');
    expect(textarea).not.toBeDisabled();
    expect(textarea).toHaveAttribute('readonly');

    fireEvent.keyDown(textarea, { key: 'Escape', isComposing: true });
    expect(stopOutputMessage).not.toHaveBeenCalled();

    fireEvent.keyDown(textarea, { key: 'Escape' });
    expect(stopOutputMessage).toHaveBeenCalledTimes(1);
  });
});
