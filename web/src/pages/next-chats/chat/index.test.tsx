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

import { TooltipProvider } from '@/components/ui/tooltip';
import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes as RouterRoutes } from 'react-router';
import Chat from './index';

const mockAddTemporaryConversation = jest.fn();
jest.mock('@/ee/pages/next-chats/chat-session-access', () => ({
  useChatSessionAccess: () => ({
    canRead: true,
    canAccessChatSettings: true,
    canManageAll: true,
    canCreateSession: true,
    canDeleteOwnSession: true,
    canManageAllSessions: true,
  }),
}));
const mockRemoveTemporaryConversation = jest.fn();
const mockHandleConversationCardClick = jest.fn();
const mockSetConversationBoth = jest.fn();
const mockRemoveSessions = jest.fn();
const mockRemoveStreamSessions = jest.fn();
const mockFetchSessionManually = jest.fn();
const mockShowEmbedModal = jest.fn();
const mockHideEmbedModal = jest.fn();
const mockSetChatSidebarCollapsed = jest.fn();
const mockSetPrimarySidebarCollapsed = jest.fn();
let mockChatSidebarCollapsed = false;

function MockRootLayout({ children }: { children: React.ReactNode }) {
  return <div>{children}</div>;
}

function MockSingleChatBox({
  onOpenReference,
}: {
  onOpenReference?: (documentId: string, chunk: never) => void;
}) {
  const handleOpenReference = () => {
    onOpenReference?.('doc-1', { id: 'chunk-1' } as never);
  };
  return (
    <div data-testid="mock-single-chat-box">
      <button type="button" onClick={handleOpenReference}>
        Open reference
      </button>
    </div>
  );
}

function MockMultipleChatBox() {
  return <div data-testid="mock-multiple-chat-box" />;
}

function MockChatSettings() {
  return <section data-testid="chat-detail-settings" />;
}

function MockConversationDropdown({ children }: { children: React.ReactNode }) {
  return children;
}

jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('react-router', () => ({
  ...jest.requireActual('react-router'),
  useParams: () => ({ id: 'chat-1' }),
}));
jest.mock('@/hooks/use-chat-sidebar-collapse', () => ({
  useChatSidebarCollapse: () => ({
    collapsed: mockChatSidebarCollapsed,
    setCollapsed: mockSetChatSidebarCollapsed,
  }),
}));
jest.mock('@/layouts/components/app-sidebar/use-sidebar-collapse', () => ({
  useSidebarCollapse: () => ({
    setCollapsed: mockSetPrimarySidebarCollapsed,
  }),
}));
jest.mock('@/layouts/root-layout', () => ({
  RootLayoutContainer: MockRootLayout,
}));
jest.mock('@/components/embed-dialog', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('@/components/embed-dialog/use-show-embed-dialog', () => ({
  useShowEmbedModal: () => ({
    showEmbedModal: mockShowEmbedModal,
    hideEmbedModal: mockHideEmbedModal,
    embedVisible: false,
    beta: '',
  }),
}));
jest.mock('@/hooks/use-chat-request', () => ({
  useFetchSessionManually: () => ({
    fetchSessionManually: mockFetchSessionManually,
  }),
  useGetChatSearchParams: () => ({ conversationId: '', isNew: '' }),
  useFetchChat: () => ({ data: { name: 'Chat app', icon: '' } }),
  useRemoveSessions: () => ({ removeSessions: mockRemoveSessions }),
}));
jest.mock('@/hooks/use-user-setting-request', () => ({
  useFetchUserInfo: () => ({ data: { id: 'user-1' } }),
}));
jest.mock('../hooks/use-click-card', () => ({
  useHandleClickConversationCard: () => ({
    handleConversationCardClick: mockHandleConversationCardClick,
    controller: new AbortController(),
    stopOutputMessage: jest.fn(),
  }),
}));
jest.mock('../hooks/use-chat-url', () => ({
  useChatUrlParams: () => ({ setConversationBoth: mockSetConversationBoth }),
}));
jest.mock('../hooks/use-select-conversation-list', () => ({
  useSelectDerivedConversationList: () => ({
    list: [
      {
        id: 'conversation-1',
        name: 'Conversation one',
        chat_id: 'chat-1',
        is_new: false,
      },
    ],
    total: 1,
    addTemporaryConversation: mockAddTemporaryConversation,
    removeTemporaryConversation: mockRemoveTemporaryConversation,
    handleInputChange: jest.fn(),
    searchString: '',
    loadingMore: false,
    handleScroll: jest.fn(),
  }),
}));
jest.mock('../chat-stream/store', () => ({
  useChatStreamStore: () => mockRemoveStreamSessions,
}));
jest.mock('./app-settings/chat-settings', () => ({
  ChatSettings: MockChatSettings,
}));
jest.mock('./chat-box/single-chat-box', () => ({
  SingleChatBox: MockSingleChatBox,
}));
jest.mock('@/components/chat-reference-panel/utils', () => ({
  getReferencePanelSizeBounds: () => ({
    defaultSize: 100 / 3,
    minSize: 100 / 3,
    maxSize: 200 / 3,
  }),
}));
jest.mock('@/components/chat-reference-panel', () => ({
  ResizableReferencePanel: ({ onClose }: { onClose?: () => void }) => (
    <>
      <div role="separator" aria-label="Resize reference panel" />
      <div data-testid="chat-reference-panel">
        <button type="button" onClick={onClose}>
          Close reference
        </button>
      </div>
    </>
  ),
}));
jest.mock('./chat-box/next-multiple-chat-box', () => ({
  MultipleChatBox: MockMultipleChatBox,
}));
jest.mock('./conversation-dropdown', () => ({
  ConversationDropdown: MockConversationDropdown,
}));

function renderChat(returnTo?: string) {
  return render(
    <MemoryRouter
      initialEntries={[
        {
          pathname: '/chat/chat-1',
          state: returnTo ? { listReturnTo: returnTo } : null,
        },
      ]}
    >
      <TooltipProvider>
        <RouterRoutes>
          <Route path="/chat/:id" element={<Chat />} />
          <Route path="/chats" element={<div>Chat list</div>} />
        </RouterRoutes>
      </TooltipProvider>
    </MemoryRouter>,
  );
}

describe('Chat layout navigation', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockChatSidebarCollapsed = false;
  });

  it('opens settings as the full right-hand view and exits through session navigation', () => {
    renderChat();

    expect(screen.getByText('Chat app')).toBeInTheDocument();
    expect(screen.getByTestId('mock-single-chat-box')).toBeInTheDocument();
    const contentFrame = screen.getByTestId('chat-detail-content-frame');

    const configurationButton = screen.getByRole('button', {
      name: 'common.configuration',
    });
    fireEvent.click(configurationButton);

    expect(configurationButton).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByTestId('chat-detail-sessions')).toBeInTheDocument();
    expect(screen.getByTestId('chat-detail-settings')).toBeInTheDocument();
    expect(
      screen.queryByTestId('mock-single-chat-box'),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByTestId('chat-detail-embed-open'),
    ).not.toBeInTheDocument();
    expect(screen.getByTestId('chat-detail-content-frame')).toBe(contentFrame);

    fireEvent.click(screen.getByTestId('chat-detail-session-new'));
    expect(screen.getByTestId('chat-settings')).toHaveAttribute(
      'aria-pressed',
      'false',
    );
    expect(screen.getByTestId('mock-single-chat-box')).toBeInTheDocument();
    expect(
      screen.queryByTestId('chat-detail-settings'),
    ).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('chat-settings'));
    fireEvent.click(screen.getByTestId('chat-detail-session-item'));
    expect(screen.getByTestId('mock-single-chat-box')).toBeInTheDocument();
    expect(
      screen.queryByTestId('chat-detail-settings'),
    ).not.toBeInTheDocument();
  });

  it('keeps the shared header and frame mounted in multiple models', () => {
    renderChat();

    const embedButton = screen.getByTestId('chat-detail-embed-open');
    const contentFrame = screen.getByTestId('chat-detail-content-frame');
    fireEvent.click(screen.getByTestId('chat-detail-multimodel-toggle'));

    expect(screen.getByTestId('chat-detail-sessions')).toBeInTheDocument();
    expect(screen.getByTestId('mock-multiple-chat-box')).toBeInTheDocument();
    expect(
      screen.queryByTestId('mock-single-chat-box'),
    ).not.toBeInTheDocument();
    expect(screen.getByTestId('chat-detail-embed-open')).toBe(embedButton);
    expect(screen.getByTestId('chat-detail-content-frame')).toBe(contentFrame);

    fireEvent.click(screen.getByTestId('chat-detail-session-item'));

    expect(screen.getByTestId('mock-single-chat-box')).toBeInTheDocument();
    expect(
      screen.queryByTestId('mock-multiple-chat-box'),
    ).not.toBeInTheDocument();
  });

  it('returns to a single conversation when creating or selecting a session', () => {
    renderChat();

    fireEvent.click(screen.getByTestId('chat-detail-multimodel-toggle'));
    fireEvent.click(screen.getByTestId('chat-detail-session-new'));

    expect(mockAddTemporaryConversation).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId('mock-single-chat-box')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('chat-detail-multimodel-toggle'));
    fireEvent.click(screen.getByTestId('chat-detail-session-item'));

    expect(mockHandleConversationCardClick).toHaveBeenCalledWith(
      'conversation-1',
      false,
    );
    expect(screen.getByTestId('mock-single-chat-box')).toBeInTheDocument();
  });

  it('replaces multiple models with settings without replacing the shared layout', () => {
    renderChat();

    const contentFrame = screen.getByTestId('chat-detail-content-frame');
    fireEvent.click(screen.getByTestId('chat-detail-multimodel-toggle'));
    fireEvent.click(screen.getByTestId('chat-settings'));

    expect(
      screen.queryByTestId('mock-single-chat-box'),
    ).not.toBeInTheDocument();
    expect(screen.getByTestId('chat-detail-settings')).toBeInTheDocument();
    expect(
      screen.queryByTestId('chat-detail-embed-open'),
    ).not.toBeInTheDocument();
    expect(screen.getByTestId('chat-detail-content-frame')).toBe(contentFrame);
    expect(
      screen.queryByTestId('mock-multiple-chat-box'),
    ).not.toBeInTheDocument();
  });

  it('uses the existing Embed into webpage dialog entry inside the page frame', () => {
    renderChat();

    const embedButton = screen.getByTestId('chat-detail-embed-open');
    const pageFrame = embedButton.closest('article');
    expect(pageFrame).not.toBeNull();
    expect(pageFrame).toContainElement(
      screen.getByTestId('chat-detail-content-frame'),
    );
    expect(screen.getByText('common.embedIntoSite')).toBeInTheDocument();
    fireEvent.click(embedButton);

    expect(mockShowEmbedModal).toHaveBeenCalledTimes(1);
  });

  it('returns to the chat list from the secondary sidebar header', () => {
    renderChat('/chats');

    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(screen.getByText('Chat list')).toBeInTheDocument();
  });

  it('returns to the chat list when opened without a list return location', () => {
    renderChat();

    fireEvent.click(screen.getByRole('button', { name: 'common.back' }));

    expect(screen.getByText('Chat list')).toBeInTheDocument();
  });

  it('collapses both sidebars from the secondary sidebar header', () => {
    renderChat();

    fireEvent.click(
      screen.getByRole('button', { name: 'sidebar.collapseSidebar' }),
    );

    expect(mockSetChatSidebarCollapsed).toHaveBeenCalledWith(true);
    expect(mockSetPrimarySidebarCollapsed).toHaveBeenCalledWith(true);
  });

  it('hides the secondary sidebar without unmounting the chat content', () => {
    mockChatSidebarCollapsed = true;
    renderChat();

    expect(
      screen.queryByTestId('chat-detail-sessions'),
    ).not.toBeInTheDocument();
    expect(screen.getByTestId('mock-single-chat-box')).toBeInTheDocument();
  });

  it('opens and closes the docked reference panel in a resizable split', () => {
    renderChat();
    expect(
      screen.queryByTestId('chat-reference-panel'),
    ).not.toBeInTheDocument();
    const contentFrame = screen.getByTestId('chat-detail-content-frame');

    fireEvent.click(screen.getByRole('button', { name: 'Open reference' }));
    expect(screen.getByTestId('chat-reference-panel')).toBeInTheDocument();
    expect(screen.getByRole('separator')).toBeInTheDocument();
    expect(screen.getByTestId('chat-detail-content-frame')).toBe(contentFrame);

    fireEvent.click(screen.getByRole('button', { name: 'Close reference' }));
    expect(
      screen.queryByTestId('chat-reference-panel'),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole('separator')).not.toBeInTheDocument();
    expect(screen.getByTestId('chat-detail-content-frame')).toBe(contentFrame);
  });
});
