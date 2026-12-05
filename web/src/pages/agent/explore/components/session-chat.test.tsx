import { act, render } from '@testing-library/react';
import { AgentSessionSource } from '@/constants/agent';
import { SessionChat } from './session-chat';

// Keep imported bindings out of type positions in this jest.mock file.
const mockNextMessageInput = jest.fn<null, [props: Record<string, unknown>]>(
  () => null,
);
const mockUseExploreUrlParams = jest.fn();
const mockShouldShowParameterDialog = jest.fn();
const mockHandlePressEnter = jest.fn();
const mockSetDerivedMessages = jest.fn();
const mockUseSendSessionMessage = jest.fn();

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
    beginInputs: [],
    shouldShowParameterDialog: mockShouldShowParameterDialog,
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

  const view = render(<SessionChat session={session as never} />);

  return {
    inputProps: mockNextMessageInput.mock.calls.at(-1)?.[0] as InputProps,
    view,
  };
}

describe('SessionChat message input source', () => {
  beforeEach(() => {
    mockNextMessageInput.mockClear();
    mockUseExploreUrlParams.mockReset();
    mockShouldShowParameterDialog.mockClear();
    mockUseSendSessionMessage.mockReset();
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
    mockShouldShowParameterDialog.mockClear();
    mockUseSendSessionMessage.mockReset();
    mockHandlePressEnter.mockReset();
    mockSetDerivedMessages.mockReset();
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
