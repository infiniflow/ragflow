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

import { fireEvent, render, screen, within } from '@testing-library/react';
import ConnectDialogModal from './connect-dialog-modal';

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));

jest.mock('../hooks', () => ({
  useConnectChatChannelDialog: jest.fn(),
}));

jest.mock('@/hooks/use-chat-request', () => ({
  useFetchChatListInfinite: jest.fn(),
  useFetchChatById: jest.fn(),
}));

jest.mock('@/hooks/use-agent-request', () => ({
  useFetchAgentListInfinite: jest.fn(),
  useFetchAgentById: jest.fn(),
}));

const chatChannelHooks = jest.requireMock('../hooks');
const chatHooks = jest.requireMock('@/hooks/use-chat-request');
const agentHooks = jest.requireMock('@/hooks/use-agent-request');

const OriginalResizeObserver = globalThis.ResizeObserver;
const OriginalScrollIntoView = Element.prototype.scrollIntoView;

beforeAll(() => {
  globalThis.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  } as unknown as typeof ResizeObserver;
  Element.prototype.scrollIntoView = () => {};
});

afterAll(() => {
  globalThis.ResizeObserver = OriginalResizeObserver;
  Element.prototype.scrollIntoView = OriginalScrollIntoView;
});

const fetchNextChatPage = jest.fn();
const fetchNextAgentPage = jest.fn();

function mockTargetPages() {
  chatHooks.useFetchChatListInfinite.mockReturnValue({
    chats: [{ id: 'chat-1', name: 'Chat one', icon: '' }],
    total: 12,
    hasNextPage: true,
    fetchNextPage: fetchNextChatPage,
    isFetching: false,
  });
  agentHooks.useFetchAgentListInfinite.mockReturnValue({
    agents: [{ id: 'agent-1', title: 'Workflow one', avatar: '' }],
    total: 3,
    hasNextPage: true,
    fetchNextPage: fetchNextAgentPage,
    isFetching: false,
  });
  chatHooks.useFetchChatById.mockReturnValue({
    data: undefined,
    isFetching: false,
  });
  agentHooks.useFetchAgentById.mockReturnValue({
    data: undefined,
    isFetching: false,
  });
}

beforeEach(() => {
  fetchNextChatPage.mockClear();
  fetchNextAgentPage.mockClear();
  mockTargetPages();
  chatChannelHooks.useConnectChatChannelDialog.mockReturnValue({
    connect: jest.fn(),
    connecting: false,
  });
});

function openSelector() {
  fireEvent.click(screen.getByRole('combobox'));
  return screen.getByRole('listbox');
}

describe('ConnectDialogModal', () => {
  it('opens on the chat category and lists paginated chats', () => {
    render(
      <ConnectDialogModal
        visible
        hideModal={jest.fn()}
        channel={{ id: 'channel-1', name: 'Slack bot' } as any}
      />,
    );

    openSelector();

    expect(
      screen.getByRole('radio', { name: /chatChannelChatTab/ }),
    ).toHaveAttribute('aria-checked', 'true');
    expect(screen.getByText('Chat one')).toBeInTheDocument();
    expect(screen.queryByText('Workflow one')).not.toBeInTheDocument();
  });

  it('opens on the agent category for an agent-bound channel', () => {
    render(
      <ConnectDialogModal
        visible
        hideModal={jest.fn()}
        channel={
          { id: 'channel-1', name: 'Slack bot', agent_id: 'agent-1' } as any
        }
      />,
    );

    openSelector();

    expect(
      within(screen.getByRole('listbox')).getByText('Workflow one'),
    ).toBeInTheDocument();
    expect(screen.queryByText('Chat one')).not.toBeInTheDocument();
  });

  it('paginates the active category on scroll', () => {
    render(
      <ConnectDialogModal
        visible
        hideModal={jest.fn()}
        channel={{ id: 'channel-1', name: 'Slack bot' } as any}
      />,
    );

    const list = openSelector();
    Object.defineProperty(list, 'scrollHeight', {
      configurable: true,
      value: 500,
    });
    Object.defineProperty(list, 'clientHeight', {
      configurable: true,
      value: 300,
    });
    Object.defineProperty(list, 'scrollTop', {
      configurable: true,
      value: 200,
    });
    fireEvent.scroll(list);

    expect(fetchNextChatPage).toHaveBeenCalled();
    expect(fetchNextAgentPage).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('radio', { name: /chatChannelAgent/ }));
    fireEvent.scroll(list);

    expect(fetchNextAgentPage).toHaveBeenCalled();
  });
});
