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
import {
  fireEvent,
  render,
  screen,
  waitForElementToBeRemoved,
} from '@testing-library/react';
import { MemoryRouter } from 'react-router';
import SharePage from '.';

const mockRemoveAllMessagesExceptFirst = jest.fn();
const sharedMessages = [
  { id: 'm1', role: 'assistant', content: 'Answer [1]' },
  { id: 'm2', role: 'assistant', content: 'Answer [2]' },
];

jest.mock('@/components/embed-container', () => ({
  EmbedContainer: (props: {
    title?: string;
    handleReset?: () => void;
    children?: any;
  }) => (
    <div>
      <button type="button" onClick={props.handleReset}>
        Reset
      </button>
      {props.children}
    </div>
  ),
}));

jest.mock('@/components/message-input/next', () => ({
  NextMessageInput: () => <div data-testid="shared-message-input" />,
}));

jest.mock('@/components/message-item', () => ({
  __esModule: true,
  default: (props: {
    item: { id: string };
    clickDocumentButton?: (documentId: string, chunk: unknown) => void;
  }) => (
    <button
      type="button"
      data-testid={`open-reference-${props.item.id}`}
      onClick={() =>
        props.clickDocumentButton?.(`doc-${props.item.id}`, {
          id: `chunk-${props.item.id}`,
          document_id: `doc-${props.item.id}`,
          document_name: `${props.item.id}.pdf`,
          positions: [[1, 2, 3, 4]],
        })
      }
    >
      open {props.item.id}
    </button>
  ),
}));

jest.mock('@/components/pdf-drawer', () => ({
  __esModule: true,
  default: () => <div data-testid="pdf-sheet" />,
}));

jest.mock('@/components/document-preview', () => {
  function MockDocumentPreview(props: { url?: string }) {
    return <div data-testid="mock-document-preview" data-url={props.url} />;
  }
  return MockDocumentPreview;
});

jest.mock('@/hooks/use-document-request', () => ({
  useGetDocumentUrl: () => (id: string) => `/api/v1/documents/${id}/preview`,
  useGetChunkHighlights: () => ({
    highlights: [],
    setWidthAndHeight: jest.fn(),
  }),
}));

jest.mock('@/hooks/use-chat-request', () => ({
  useFetchExternalChatInfo: () => ({
    data: { title: 'Shared chat', avatar: '' },
  }),
}));

jest.mock('../hooks/use-send-shared-message', () => ({
  useGetSharedChatSearchParams: () => ({
    sharedId: 'shared-1',
    locale: undefined,
    theme: 'light',
    visibleAvatar: true,
  }),
  useSendSharedMessage: () => ({
    handlePressEnter: jest.fn(),
    draft: {},
    handleInputChange: jest.fn(),
    value: '',
    sendLoading: false,
    derivedMessages: sharedMessages,
    hasError: false,
    stopOutputMessage: jest.fn(),
    virtualizer: {},
    messageContainerRef: { current: null },
    removeAllMessagesExceptFirst: mockRemoveAllMessagesExceptFirst,
  }),
}));

jest.mock('../hooks/use-message-references', () => ({
  useMessageReferences: () => new Map(),
}));

jest.mock('@/components/virtual-message-list', () => ({
  VirtualMessageList: (props: {
    items: Array<{ id: string }>;
    renderItem: (item: { id: string }, index: number) => any;
  }) => (
    <div>
      {props.items.map((item, i) => (
        <div key={item.id}>{props.renderItem(item, i)}</div>
      ))}
    </div>
  ),
}));

function renderSharePage() {
  return render(
    <MemoryRouter initialEntries={['/chats/share?shared_id=shared-1']}>
      <TooltipProvider>
        <SharePage />
      </TooltipProvider>
    </MemoryRouter>,
  );
}

describe('SharePage reference panel', () => {
  it('opens the docked reference panel instead of PdfSheet and switches documents', async () => {
    renderSharePage();

    expect(screen.queryByTestId('chat-reference-panel')).toBeNull();
    fireEvent.click(screen.getByTestId('open-reference-m1'));

    expect(screen.getByTestId('chat-reference-panel')).toBeInTheDocument();
    expect(screen.queryByTestId('pdf-sheet')).toBeNull();
    expect(screen.getByText('m1.pdf')).toBeInTheDocument();
    expect(screen.getByTestId('mock-document-preview')).toHaveAttribute(
      'data-url',
      '/api/v1/documents/doc-m1/preview',
    );

    fireEvent.click(screen.getByTestId('open-reference-m2'));
    expect(screen.getByText('m2.pdf')).toBeInTheDocument();

    fireEvent.click(screen.getByTestId('chat-reference-panel-close'));
    await waitForElementToBeRemoved(() =>
      screen.queryByTestId('chat-reference-panel'),
    );
  });

  it('closes the reference panel when resetting the conversation', async () => {
    renderSharePage();

    fireEvent.click(screen.getByTestId('open-reference-m1'));
    expect(screen.getByTestId('chat-reference-panel')).toBeInTheDocument();

    fireEvent.click(screen.getByText('Reset'));
    expect(mockRemoveAllMessagesExceptFirst).toHaveBeenCalled();
    await waitForElementToBeRemoved(() =>
      screen.queryByTestId('chat-reference-panel'),
    );
  });
});
