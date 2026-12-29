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

import { act, renderHook } from '@testing-library/react';
import { AgentSessionSource } from '@/constants/agent';
import { BeginId } from '../../constant';
import { useSendSessionMessage } from './use-send-session-message';

const mockUseExploreUrlParams = jest.fn();
const mockSendPressEnter = jest.fn();
const mockCreateAgentSession = jest.fn();
const mockSetSessionId = jest.fn();

let mockQuestion = 'Hello';
let mockCanvasDsl: Record<string, unknown> = {};

jest.mock('@/hooks/use-agent-request', () => ({
  useFetchAgent: () => ({ data: { dsl: mockCanvasDsl } }),
  useCreateAgentSession: () => ({
    createAgentSession: mockCreateAgentSession,
  }),
}));

jest.mock('@/pages/agent/chat/use-send-agent-message', () => ({
  useSendAgentMessage: () => ({
    value: mockQuestion,
    derivedMessages: [],
    handlePressEnter: mockSendPressEnter,
    setDerivedMessages: jest.fn(),
    addPrologue: jest.fn(),
  }),
}));

jest.mock('react-router', () => ({
  useParams: () => ({ id: 'canvas-1' }),
}));

jest.mock('./use-explore-url-params', () => ({
  useExploreUrlParams: () => mockUseExploreUrlParams(),
}));

// Keep imported bindings out of type positions in this jest.mock file.
type BeginInput = {
  key: string;
  type: string;
  value: string;
  optional: boolean;
  name: string;
  options: [];
};

type SessionDetail = { id: string; source: string };

const cityInput = { type: 'line', name: 'City', optional: false };
const submittedInputs: BeginInput[] = [
  { ...cityInput, key: 'city', value: 'Paris', options: [] },
];

const dslWithBeginInputs = {
  graph: {
    nodes: [{ id: BeginId, data: { form: { inputs: { city: cityInput } } } }],
  },
};

function sessionDetail(
  id: string,
  source: string = AgentSessionSource.Agent,
): SessionDetail {
  return { id, source };
}

type Conversation = {
  sessionId?: string;
  isNew?: string;
  session?: SessionDetail;
};

function renderHooked(session?: SessionDetail) {
  return renderHook(
    ({ session }: { session?: SessionDetail }) =>
      useSendSessionMessage(session as never),
    { initialProps: { session } },
  );
}

type HookView = ReturnType<typeof renderHooked>;

let hookView: HookView;

function selectConversation(conversation: Conversation) {
  mockUseExploreUrlParams.mockReturnValue({
    sessionId: conversation.sessionId,
    isNew: conversation.isNew,
    setSessionId: mockSetSessionId,
  });
  hookView.rerender({ session: conversation.session });
}

function renderSendSessionMessage(conversation: Conversation = {}) {
  mockUseExploreUrlParams.mockReturnValue({
    sessionId: conversation.sessionId,
    isNew: conversation.isNew,
    setSessionId: mockSetSessionId,
  });

  hookView = renderHooked(conversation.session);

  return hookView;
}

async function pressEnter(view: HookView) {
  let sent: boolean | undefined;

  await act(async () => {
    sent = await view.result.current.handlePressEnter();
  });

  return sent;
}

describe('useSendSessionMessage Begin inputs', () => {
  beforeEach(() => {
    mockUseExploreUrlParams.mockReset();
    mockSendPressEnter.mockReset();
    mockSendPressEnter.mockResolvedValue(true);
    mockCreateAgentSession.mockReset();
    mockSetSessionId.mockReset();
    mockSetSessionId.mockImplementation((id: string) => {
      mockUseExploreUrlParams.mockReturnValue({
        sessionId: id,
        isNew: 'false',
        setSessionId: mockSetSessionId,
      });
    });
    mockCanvasDsl = {};
    mockQuestion = 'Hello';
  });

  it('limits the session name to 30 code points and keeps the full first question', async () => {
    mockQuestion = '站'.repeat(29) + '🔋' + '测'.repeat(601);
    mockCreateAgentSession.mockResolvedValue({ id: 'new' });
    const view = renderSendSessionMessage({ isNew: 'true' });
    await expect(pressEnter(view)).resolves.toBe(true);
    expect(mockCreateAgentSession).toHaveBeenCalledWith({
      id: 'canvas-1',
      name: '站'.repeat(29) + '🔋',
    });
    expect(view.result.current.value).toBe(mockQuestion);
  });

  it('sends without the parameter dialog when the Begin operator has no inputs', async () => {
    const view = renderSendSessionMessage({
      sessionId: 'session-1',
      session: sessionDetail('session-1'),
    });

    await expect(pressEnter(view)).resolves.toBe(true);

    expect(view.result.current.parameterDialogVisible).toBe(false);
    expect(mockSendPressEnter).toHaveBeenCalledWith({
      exploreSessionId: 'session-1',
      beginInputs: undefined,
    });
  });

  it('opens the parameter dialog instead of sending while the inputs are missing', async () => {
    mockCanvasDsl = dslWithBeginInputs;
    const view = renderSendSessionMessage({ isNew: 'true' });

    await expect(pressEnter(view)).resolves.toBe(false);

    expect(view.result.current.parameterDialogVisible).toBe(true);
    expect(mockCreateAgentSession).not.toHaveBeenCalled();
    expect(mockSendPressEnter).not.toHaveBeenCalled();
  });

  it('resumes the interrupted send with the submitted inputs', async () => {
    mockCanvasDsl = dslWithBeginInputs;
    mockCreateAgentSession.mockResolvedValue({ id: 'session-created' });
    const view = renderSendSessionMessage({ isNew: 'true' });

    await pressEnter(view);

    await act(async () => {
      await view.result.current.handleParametersOk(submittedInputs);
    });

    expect(view.result.current.parameterDialogVisible).toBe(false);
    expect(view.result.current.isBeginParamsMissing).toBe(false);
    expect(mockSendPressEnter).toHaveBeenCalledWith({
      exploreSessionId: 'session-created',
      beginInputs: submittedInputs,
    });
  });

  it('keeps the message unsent when the parameter dialog is dismissed', async () => {
    mockCanvasDsl = dslWithBeginInputs;
    const view = renderSendSessionMessage({ isNew: 'true' });

    await pressEnter(view);

    act(() => {
      view.result.current.hideParameterDialog();
    });

    expect(view.result.current.parameterDialogVisible).toBe(false);
    expect(mockSendPressEnter).not.toHaveBeenCalled();

    await expect(pressEnter(view)).resolves.toBe(false);
    expect(view.result.current.parameterDialogVisible).toBe(true);
  });

  it('does not send when inputs are filled in ahead of a message', async () => {
    mockCanvasDsl = dslWithBeginInputs;
    const view = renderSendSessionMessage({
      sessionId: 'session-1',
      session: sessionDetail('session-1'),
    });

    act(() => {
      view.result.current.openParameterDialog();
    });

    await act(async () => {
      await view.result.current.handleParametersOk(submittedInputs);
    });

    expect(mockSendPressEnter).not.toHaveBeenCalled();

    await expect(pressEnter(view)).resolves.toBe(true);
    expect(mockSendPressEnter).toHaveBeenCalledWith({
      exploreSessionId: 'session-1',
      beginInputs: submittedInputs,
    });
  });

  it('asks again for a session whose inputs were replaced by another session', async () => {
    mockCanvasDsl = dslWithBeginInputs;
    const view = renderSendSessionMessage({
      sessionId: 'session-1',
      session: sessionDetail('session-1'),
    });

    await act(async () => {
      await view.result.current.handleParametersOk(submittedInputs);
    });
    expect(view.result.current.isBeginParamsMissing).toBe(false);

    selectConversation({
      sessionId: 'session-2',
      session: sessionDetail('session-2'),
    });
    expect(view.result.current.isBeginParamsMissing).toBe(true);

    await act(async () => {
      await view.result.current.handleParametersOk(submittedInputs);
    });
    selectConversation({
      sessionId: 'session-1',
      session: sessionDetail('session-1'),
    });

    expect(view.result.current.isBeginParamsMissing).toBe(true);
  });

  it('keeps the inputs of a session that was only left to view another one', async () => {
    mockCanvasDsl = dslWithBeginInputs;
    const view = renderSendSessionMessage({
      sessionId: 'session-1',
      session: sessionDetail('session-1'),
    });

    await act(async () => {
      await view.result.current.handleParametersOk(submittedInputs);
    });
    selectConversation({
      sessionId: 'session-2',
      session: sessionDetail('session-2'),
    });
    selectConversation({
      sessionId: 'session-1',
      session: sessionDetail('session-1'),
    });

    expect(view.result.current.isBeginParamsMissing).toBe(false);
  });

  it('sends an embedded session without asking for the inputs', async () => {
    mockCanvasDsl = dslWithBeginInputs;
    const view = renderSendSessionMessage({
      sessionId: 'session-embed',
      session: sessionDetail('session-embed', AgentSessionSource.EmbedWeb),
    });

    await expect(pressEnter(view)).resolves.toBe(true);

    expect(view.result.current.parameterDialogVisible).toBe(false);
    expect(mockSendPressEnter).toHaveBeenCalledTimes(1);
  });
});
