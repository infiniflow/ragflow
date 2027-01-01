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

import { act, render, waitFor } from '@testing-library/react';

import { ChatSessionSource, MessageType } from '@/constants/chat';
import { SingleChatBox } from './single-chat-box';
import { useChatStreamStore } from '../../chat-stream/store';
import {
  fetchTurn,
  fetchSessionHistory,
} from '@/services/chat-completion-stream';

const mockTurnText = jest.fn();
jest.mock('@/services/next-chat-service', () => ({
  requestChatTurnText: (...args: unknown[]) => mockTurnText(...args),
}));
const mockHydrateFromServer = jest.fn();
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('../../chat-stream/turn-view', () => ({ ChatTurnView: () => null }));
jest.mock('../../chat-stream/queue', () => ({ ChatQueue: () => null }));
jest.mock('@/services/chat-completion-stream', () => ({
  fetchTurn: jest.fn(),
  fetchSessionHistory: jest.fn(),
}));
jest.mock('@/ee/pages/next-chats/chat-session-access', () => ({
  useChatSessionAccess: () => ({
    canSend: true,
    canFeedback: true,
    canDeleteMessages: true,
  }),
}));
const mockUseGetChatSearchParams = jest.fn();
const mockNextMessageInput = jest.fn<null, [props: Record<string, unknown>]>(
  () => null,
);
const mockMessageItem = jest.fn<null, [props: Record<string, unknown>]>(
  () => null,
);
const mockMessages = [
  { id: 'message-id', role: MessageType.User, content: 'Message' },
];

jest.mock('@/components/message-input/next', () => ({
  NextMessageInput: (props: Record<string, unknown>) =>
    mockNextMessageInput(props),
}));
jest.mock(
  '@/components/message-item',
  () => (props: Record<string, unknown>) => mockMessageItem(props),
);
jest.mock('@/components/virtual-message-list', () => ({
  VirtualMessageList: ({
    items,
    renderItem,
  }: {
    items: unknown[];
    renderItem: (item: unknown, index: number) => null;
  }) =>
    items.map((item, index) => (
      <div key={index}>{renderItem(item, index)}</div>
    )),
}));
jest.mock('@/components/pdf-drawer', () => () => null);
jest.mock('@/components/pdf-drawer/hooks', () => ({
  useClickDrawer: () => ({
    visible: false,
    hideModal: jest.fn(),
    documentId: '',
    selectedChunk: undefined,
    clickDocumentButton: jest.fn(),
  }),
}));
const mockUseFetchChat = jest.fn<{ data: Record<string, unknown> }, []>(() => ({
  data: { icon: '' },
}));
jest.mock('@/hooks/use-chat-request', () => ({
  useFetchChat: () => mockUseFetchChat(),
  useGetChatSearchParams: () => mockUseGetChatSearchParams(),
}));
jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchUserInfo: () => ({ data: { id: 'user', nickname: '', avatar: '' } }),
}));
jest.mock('@/utils/chat', () => ({
  buildMessageListWithUuid: (messages: unknown) => messages,
  buildMessageUuidWithRole: () => 'message-key',
}));
jest.mock('../../hooks/use-button-disabled', () => ({
  useGetSendButtonDisabled: () => false,
  useSendButtonDisabled: () => false,
}));
jest.mock('../../hooks/use-create-conversation', () => ({
  useCreateConversationBeforeUploadDocument: () => ({
    createConversationBeforeUploadDocument: jest.fn(),
  }),
}));
const mockSetValue = jest.fn();
let mockCompletedTurn: { sessionId: string; turnId: string } | undefined;
jest.mock('../../hooks/use-send-chat-message', () => ({
  useSendMessage: () => ({
    value: '',

    setValue: mockSetValue,
    scrollRef: { current: null },
    messageContainerRef: { current: null },
    sendLoading: false,
    messages: mockCompletedTurn
      ? [
          {
            role: 'assistant',
            id: 'done',
            turn_id: mockCompletedTurn.turnId,
            content: 'Done',
          },
        ]
      : mockMessages,
    isUploading: false,
    handleInputChange: jest.fn(),
    handlePressEnter: jest.fn(),
    regenerateMessage: jest.fn(),
    removeMessageById: jest.fn(),
    handleUploadFile: jest.fn(),
    removeFile: jest.fn(),
    hydrateFromServer: mockHydrateFromServer,
    stopOutputMessage: jest.fn(),
  }),
}));
jest.mock('../../utils', () => ({
  buildMessageItemReference: () => undefined,
}));
jest.mock('../use-show-internet', () => ({
  useShowInternet: () => false,
}));

function buildConversation(id: string, source = ChatSessionSource.Normal) {
  return {
    id,
    chat_id: 'chat-id',
    name: 'Conversation',
    source,
    avatar: '',
    create_date: '',
    create_time: 0,
    update_date: '',
    update_time: 0,
    is_new: true as const,
    messages: [
      {
        id: 'old-message',
        role: MessageType.User,
        content: 'Old conversation message',
      },
    ],
  };
}

describe('SingleChatBox conversation hydration', () => {
  beforeEach(() => {
    useChatStreamStore.setState({ sessions: {} });
    mockHydrateFromServer.mockClear();
    mockUseGetChatSearchParams.mockReset();
    mockUseFetchChat.mockReturnValue({ data: { icon: '' } });
    mockNextMessageInput.mockClear();
    mockMessageItem.mockClear();
  });

  it('offers an editable draft in normal Chat without any setup', async () => {
    jest.useFakeTimers();
    try {
      mockCompletedTurn = { sessionId: 'normal', turnId: 'turn' };
      useChatStreamStore.getState().ensureSession('normal', 'chat-id');
      useChatStreamStore
        .getState()
        .patchSession('normal', { prediction: { turnId: 'turn' } });
      mockUseGetChatSearchParams.mockReturnValue({ conversationId: 'normal' });
      mockUseFetchChat.mockReturnValue({ data: { id: 'chat-id' } });
      mockTurnText.mockResolvedValueOnce('Add a table');
      render(<SingleChatBox conversation={buildConversation('normal')} />);
      await act(async () => {
        await jest.advanceTimersByTimeAsync(301);
      });
      expect(mockTurnText).toHaveBeenCalledWith(
        'chat-id',
        'normal',
        'turn',
        'prediction',
      );
      const input = mockNextMessageInput.mock.calls.at(-1)![0];
      expect(input.promptSuggestion).toBe('Add a table');
      expect(mockSetValue).not.toHaveBeenCalled();
      act(() => {
        (input.onAcceptSuggestion as () => void)();
      });
      expect(mockSetValue).toHaveBeenCalledWith('Add a table');
      expect(
        useChatStreamStore.getState().sessions.normal.prediction?.text,
      ).toBe('Add a table');
    } finally {
      mockCompletedTurn = undefined;
      jest.useRealTimers();
    }
  });

  it('checks a restored turn until release and loads the saved reply', async () => {
    jest.useFakeTimers();
    try {
      const id = 'restored';
      const conversation = { ...buildConversation(id), active_turn_id: 'turn' };
      mockUseGetChatSearchParams.mockReturnValue({ conversationId: id });
      const state = useChatStreamStore.getState();
      state.ensureSession(id, 'chat-id');
      state.patchSession(id, {
        messages: [{ ...conversation.messages[0], turn_id: 'turn' }],
      });
      jest
        .mocked(fetchTurn)
        .mockResolvedValueOnce({ phase: 'running', turn_id: 'turn' })
        .mockResolvedValueOnce({
          phase: 'completed',
          turn_id: 'turn',
          released: true,
          saved: true,
        });
      jest
        .mocked(fetchSessionHistory)
        .mockResolvedValueOnce([
          { role: MessageType.Assistant, id: 'answer', content: 'done' },
        ]);
      render(<SingleChatBox conversation={conversation} />);
      await act(async () => {
        await jest.advanceTimersByTimeAsync(2100);
      });
      expect(fetchTurn).toHaveBeenCalledTimes(2);
      expect(
        useChatStreamStore.getState().sessions[id].messages.at(-1)?.content,
      ).toBe('done');
    } finally {
      jest.useRealTimers();
    }
  });

  it('tells the reader that an active knowledge layer runs this turn in agentic mode', () => {
    mockUseGetChatSearchParams.mockReturnValue({
      conversationId: 'current-conversation',
    });
    mockUseFetchChat.mockReturnValue({
      data: {
        icon: '',
        prompt_config: {
          ontology: {
            enabled: true,
            model_id: 'tpl-1',
            knowledge_dataset_ids: ['kb-1'],
          },
        },
      },
    });

    const { getByTestId } = render(
      <SingleChatBox
        conversation={buildConversation('current-conversation')}
      />,
    );

    expect(getByTestId('chat-ontology-agentic-hint')).toHaveTextContent(
      'chat.knowledgeLayerActiveHint',
    );
  });

  it('does not claim the knowledge layer is active for a partial or disabled binding', () => {
    mockUseGetChatSearchParams.mockReturnValue({
      conversationId: 'current-conversation',
    });
    mockUseFetchChat.mockReturnValue({
      data: {
        icon: '',
        prompt_config: {
          ontology: { enabled: true, model_id: 'tpl-1' },
        },
      },
    });

    const { queryByTestId } = render(
      <SingleChatBox
        conversation={buildConversation('current-conversation')}
      />,
    );

    expect(queryByTestId('chat-ontology-agentic-hint')).not.toBeInTheDocument();
  });

  it('ignores stale messages while the URL points to a new conversation', () => {
    mockUseGetChatSearchParams.mockReturnValue({
      conversationId: 'new-conversation',
    });

    render(
      <SingleChatBox conversation={buildConversation('old-conversation')} />,
    );

    expect(mockHydrateFromServer).not.toHaveBeenCalled();
  });

  it('hydrates messages when the conversation matches the URL', async () => {
    const conversation = buildConversation('current-conversation');
    mockUseGetChatSearchParams.mockReturnValue({
      conversationId: conversation.id,
    });

    render(<SingleChatBox conversation={conversation} />);

    await waitFor(() => {
      expect(mockHydrateFromServer).toHaveBeenCalledWith(
        conversation.id,
        conversation.messages,
      );
    });
  });

  it.each([
    { source: ChatSessionSource.Normal, expectedDisabled: false },
    { source: ChatSessionSource.ChatChannel, expectedDisabled: true },
    { source: ChatSessionSource.EmbedWeb, expectedDisabled: true },
  ])(
    'sets the message input disabled state for $source conversations',
    ({ source, expectedDisabled }) => {
      const conversation = buildConversation('current-conversation', source);
      mockUseGetChatSearchParams.mockReturnValue({
        conversationId: conversation.id,
      });

      render(<SingleChatBox conversation={conversation} />);

      const inputProps = mockNextMessageInput.mock.calls.at(-1)?.[0];
      expect(inputProps).toMatchObject({
        disabled: expectedDisabled,
        sendDisabled: expectedDisabled,
      });
    },
  );

  it.each([
    { source: ChatSessionSource.Normal, expectedActions: true },
    { source: ChatSessionSource.ChatChannel, expectedActions: false },
    { source: ChatSessionSource.EmbedWeb, expectedActions: false },
  ])(
    'sets message actions for $source conversations',
    ({ source, expectedActions }) => {
      const conversation = buildConversation('current-conversation', source);
      mockUseGetChatSearchParams.mockReturnValue({
        conversationId: conversation.id,
      });

      render(<SingleChatBox conversation={conversation} />);

      const messageItemProps = mockMessageItem.mock.calls.at(-1)?.[0];
      const expectedAction = expectedActions ? expect.any(Function) : undefined;
      expect(messageItemProps).toMatchObject({
        regenerateMessage: expectedAction,
        removeMessageById: expectedAction,
        showLikeButton: expectedActions,
      });
    },
  );
});
