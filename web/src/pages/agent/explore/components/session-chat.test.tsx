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

import { act, fireEvent, render } from '@testing-library/react';
import { TooltipProvider } from '@/components/ui/tooltip';
import { AgentSessionSource } from '@/constants/agent';
import { removeThinkSection } from '@/utils/chat';
import { SessionChat } from './session-chat';

// Keep imported bindings out of type positions in this jest.mock file.
const mockNextMessageInput = jest.fn<null, [props: Record<string, unknown>]>(
  () => null,
);
const mockUseExploreUrlParams = jest.fn();
const mockHandlePressEnter = jest.fn();
const mockSetDerivedMessages = jest.fn();
const mockOpenParameterDialog = jest.fn();
const mockUseSendSessionMessage = jest.fn();
const mockUseCanSendAgentSession = jest.fn();

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('@/components/message-input/next', () => ({
  NextMessageInput: (props: Record<string, unknown>) =>
    mockNextMessageInput(props),
}));
jest.mock('@/components/next-markdown-content', () => () => null);
jest.mock('@/components/next-message-item', () => () => null);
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
jest.mock('@/components/virtual-message-list', () => ({
  VirtualMessageList: () => null,
}));
jest.mock('@/hooks/use-agent-request', () => ({
  useUploadAgentFileWithProgress: () => ({
    uploadAgentFile: jest.fn(),
    loading: false,
  }),
}));
jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchUserInfo: () => ({ data: { nickname: '', avatar: '' } }),
}));
jest.mock('@/pages/agent/debug-content', () => () => null);
jest.mock('@/pages/agent/hooks/use-chat-logic', () => ({
  useAwaitComponentData: () => ({
    buildInputList: () => [],
    handleOk: jest.fn(),
    isWaiting: false,
  }),
}));
jest.mock('@/pages/agent/share/parameter-dialog', () => ({
  ParameterDialog: () => null,
}));
jest.mock('@/ee/pages/agent/use-can-send-agent-session', () => ({
  useCanSendAgentSession: () => mockUseCanSendAgentSession(),
}));
jest.mock('../hooks/use-explore-url-params', () => ({
  useExploreUrlParams: () => mockUseExploreUrlParams(),
}));
jest.mock('../hooks/use-send-session-message', () => ({
  useSendSessionMessage: () => ({
    value: 'Hello',
    derivedMessages: [],
    virtualizer: {},
    messageContainerRef: { current: null },
    sendLoading: false,
    handleInputChange: jest.fn(),
    handlePressEnter: mockHandlePressEnter,
    stopOutputMessage: jest.fn(),
    sendFormMessage: jest.fn(),
    canvasInfo: {},
    findReferenceByMessageId: jest.fn(),
    appendUploadResponseList: jest.fn(),
    removeFile: jest.fn(),
    parameterDialogVisible: false,
    handleParametersOk: jest.fn(),
    openParameterDialog: mockOpenParameterDialog,
    beginInputs: [],
    beginParams: [],
    isBeginParamsMissing: false,
    isEmbedSession: false,
    setDerivedMessages: mockSetDerivedMessages,
    streamSessionId: undefined,
    requestedSessionId: undefined,
    reapplyStreamedAnswer: jest.fn(),
    ...mockUseSendSessionMessage(),
  }),
}));

type SessionDetail = {
  id: string;
  source: string | null;
  message: unknown[];
};

type InputProps = Record<
  string,
  (props: Record<string, unknown>) => Promise<unknown>
>;

function renderSessionChat(options: {
  sessionId?: string;
  isNew?: string;
  session?: SessionDetail;
}) {
  const {
    sessionId = 'session-1',
    isNew = 'false',
    session = {
      id: sessionId,
      source: AgentSessionSource.Agent,
      message: [],
    },
  } = options;
  mockUseExploreUrlParams.mockReturnValue({ sessionId, isNew });

  const view = render(<SessionChat session={session as never} />, {
    wrapper: TooltipProvider,
  });

  return {
    inputProps: mockNextMessageInput.mock.calls.at(-1)?.[0] as InputProps,
    view,
  };
}

describe('SessionChat message input source', () => {
  beforeEach(() => {
    mockNextMessageInput.mockClear();
    mockUseExploreUrlParams.mockReset();
    mockUseSendSessionMessage.mockReset();
    mockUseCanSendAgentSession.mockReset();
    mockUseCanSendAgentSession.mockReturnValue(true);
  });

  it.each([
    { source: AgentSessionSource.Agent, expectedDisabled: false },
    { source: AgentSessionSource.Workflow, expectedDisabled: false },
    { source: null, expectedDisabled: false },
    { source: AgentSessionSource.ChatChannel, expectedDisabled: true },
    { source: AgentSessionSource.EmbedWeb, expectedDisabled: true },
  ])(
    'sets input disabled state for source $source',
    ({ source, expectedDisabled }) => {
      const { inputProps } = renderSessionChat({
        session: { id: 'session-1', source, message: [] },
      });

      expect(inputProps).toMatchObject({
        disabled: expectedDisabled,
        sendDisabled: expectedDisabled,
      });
    },
  );

  it('disables input while the selected session detail is pending', () => {
    const { inputProps } = renderSessionChat({
      sessionId: 'session-2',
      session: {
        id: 'session-1',
        source: AgentSessionSource.Agent,
        message: [],
      },
    });

    expect(inputProps).toMatchObject({ disabled: true, sendDisabled: true });
  });

  it('disables input when the sender may not run the session', () => {
    mockUseCanSendAgentSession.mockReturnValue(false);
    const { inputProps } = renderSessionChat({
      session: {
        id: 'session-1',
        source: AgentSessionSource.Agent,
        message: [],
      },
    });

    expect(inputProps).toMatchObject({ disabled: true, sendDisabled: true });
  });

  it('does not carry a previous channel source into a new session', () => {
    const { inputProps } = renderSessionChat({
      sessionId: undefined,
      isNew: 'true',
      session: {
        id: 'session-channel',
        source: AgentSessionSource.ChatChannel,
        message: [],
      },
    });

    expect(inputProps).toMatchObject({ disabled: false, sendDisabled: false });
  });
});

describe('SessionChat message hydration', () => {
  const sessionDetail = (id: string, message: unknown[]): SessionDetail => ({
    id,
    source: AgentSessionSource.Agent,
    message,
  });

  // The backend files the question and its answer under the same message id.
  const persistedQuestion = [
    { id: 'message-1', role: 'user', content: '你好' },
  ];

  function renderNewConversation(value = '你好') {
    mockUseSendSessionMessage.mockReturnValue({ value });
    return renderSessionChat({
      sessionId: undefined,
      isNew: 'true',
      session: sessionDetail('session-old', []),
    });
  }

  function selectSession(view: unknown, session: SessionDetail) {
    mockUseExploreUrlParams.mockReturnValue({
      sessionId: session.id,
      isNew: 'false',
    });
    (view as { rerender: (ui: unknown) => void }).rerender(
      <SessionChat session={session as never} />,
    );
  }

  beforeEach(() => {
    mockNextMessageInput.mockClear();
    mockUseExploreUrlParams.mockReset();
    mockUseSendSessionMessage.mockReset();
    mockHandlePressEnter.mockReset();
    mockSetDerivedMessages.mockReset();
    mockOpenParameterDialog.mockReset();
  });

  it.each([
    { detail: [], name: 'no messages yet' },
    {
      detail: persistedQuestion,
      name: 'only the persisted question',
    },
  ])(
    'keeps the sent question when the created session detail holds $name',
    async ({ detail }) => {
      mockHandlePressEnter.mockResolvedValue(true);
      const { inputProps, view } = renderNewConversation();

      await act(async () => {
        await inputProps.onPressEnter({});
      });
      mockSetDerivedMessages.mockClear();

      const created = sessionDetail('session-created', []);
      selectSession(view, created);
      selectSession(view, sessionDetail('session-created', detail));

      expect(mockSetDerivedMessages).not.toHaveBeenCalled();
    },
  );

  it('replaces the list with the detail of a session the user selects', async () => {
    mockHandlePressEnter.mockResolvedValue(true);
    const { inputProps, view } = renderNewConversation();

    await act(async () => {
      await inputProps.onPressEnter({});
    });
    selectSession(view, sessionDetail('session-created', []));
    mockSetDerivedMessages.mockClear();

    const history = [
      ...persistedQuestion,
      { id: 'message-1', role: 'assistant', content: '你好！' },
    ];
    selectSession(view, sessionDetail('session-other', history));

    expect(mockSetDerivedMessages).toHaveBeenLastCalledWith(history);
  });

  it('hydrates the selected session when the question was not sent', async () => {
    mockHandlePressEnter.mockResolvedValue(false);
    const { inputProps, view } = renderNewConversation();

    await act(async () => {
      await inputProps.onPressEnter({});
    });
    mockSetDerivedMessages.mockClear();

    selectSession(view, sessionDetail('session-1', persistedQuestion));

    expect(mockSetDerivedMessages).toHaveBeenLastCalledWith(persistedQuestion);
  });

  it('restores a saved answer after a legacy reasoning fence', () => {
    const id = 'historical-answer';
    renderSessionChat({
      sessionId: 'saved-session',
      isNew: 'false',
      session: {
        id: 'saved-session',
        source: null,
        message: [
          {
            id,
            role: 'assistant',
            content: '<think>Reasoning\n~~~xml\nexample\n</think>Saved answer.',
          },
        ],
      },
    });

    const [messages] = mockSetDerivedMessages.mock.lastCall ?? [];
    expect(messages[0].id).toBe(id);
    expect(removeThinkSection(messages[0].content)).toBe('Saved answer.');
  });

  it('hydrates the selected session when the input is empty', async () => {
    mockHandlePressEnter.mockResolvedValue(true);
    const { inputProps, view } = renderNewConversation('   ');

    await act(async () => {
      await inputProps.onPressEnter({});
    });
    mockSetDerivedMessages.mockClear();

    selectSession(view, sessionDetail('session-1', persistedQuestion));

    expect(mockSetDerivedMessages).toHaveBeenLastCalledWith(persistedQuestion);
  });
});

describe('SessionChat Begin parameters', () => {
  const beginInputs = [{ key: 'city', name: 'City', type: 'line' }];
  const missingText = 'explore.beginParametersRequired';

  beforeEach(() => {
    mockNextMessageInput.mockClear();
    mockUseExploreUrlParams.mockReset();
    mockUseSendSessionMessage.mockReset();
    mockOpenParameterDialog.mockReset();
  });

  it('shows no parameter bar when the Begin operator has no inputs', () => {
    const { view } = renderSessionChat({});

    expect(view.queryByTestId('agent-explore-begin-parameters')).toBeNull();
    expect(
      view.queryByTestId('agent-explore-begin-parameters-missing'),
    ).toBeNull();
  });

  it('asks for the inputs before the first message and opens the dialog on request', () => {
    mockUseSendSessionMessage.mockReturnValue({
      beginInputs,
      isBeginParamsMissing: true,
    });
    const { view } = renderSessionChat({});

    expect(view.getByText(missingText)).toBeInTheDocument();
    expect(view.queryByTestId('agent-explore-begin-parameters')).toBeNull();

    fireEvent.click(
      view.getByRole('button', { name: 'explore.fillBeginParameters' }),
    );

    expect(mockOpenParameterDialog).toHaveBeenCalledTimes(1);
  });

  it('lists the submitted inputs and offers no way to change them', () => {
    mockUseSendSessionMessage.mockReturnValue({
      beginInputs,
      beginParams: [{ ...beginInputs[0], value: 'Paris' }],
      isBeginParamsMissing: false,
    });
    const { view } = renderSessionChat({});

    expect(view.getByText('City: Paris')).toBeInTheDocument();
    expect(
      view.queryByTestId('agent-explore-begin-parameters-missing'),
    ).toBeNull();
    expect(
      view.queryByRole('button', { name: 'explore.fillBeginParameters' }),
    ).toBeNull();
  });

  it('shows no parameter bar in an embedded session', () => {
    mockUseSendSessionMessage.mockReturnValue({
      beginInputs,
      isBeginParamsMissing: true,
      isEmbedSession: true,
    });
    const { view } = renderSessionChat({});

    expect(view.queryByText(missingText)).toBeNull();
  });
});
