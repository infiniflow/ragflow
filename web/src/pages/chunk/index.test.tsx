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

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { MemoryRouter } from 'react-router';

jest.mock('react-i18next', () => {
  const t = (key: string) => key;
  return {
    ...jest.requireActual('react-i18next'),
    useTranslation: () => ({ t }),
  };
});

jest.mock('@/services/knowledge-service', () => ({
  __esModule: true,
  default: { chunkList: jest.fn(), rmChunk: jest.fn(), switchChunk: jest.fn() },
}));

jest.mock('@/hooks/common-hooks', () => ({
  ...jest.requireActual('@/hooks/common-hooks'),
  // Confirm at once: the dialog is not under test.
  useShowDeleteConfirm:
    () =>
    ({ onOk }: { onOk: () => Promise<number> }) =>
      onOk(),
}));

// jsdom has no layout, so the real virtualizer would render no rows.
jest.mock('@tanstack/react-virtual', () => ({
  useVirtualizer: ({ count }: { count: number }) => ({
    getTotalSize: () => 0,
    measureElement: () => {},
    getVirtualItems: () =>
      Array.from({ length: count }, (_, index) => ({
        index,
        key: index,
        start: 0,
      })),
  }),
}));

jest.mock('./components/chunk-card', () => ({
  __esModule: true,
  default: ({
    item,
    checked,
    handleCheckboxClick,
  }: {
    item: { chunk_id: string };
    checked: boolean;
    handleCheckboxClick: (id: string, checked: boolean) => void;
  }) => (
    <input
      type="checkbox"
      aria-label={item.chunk_id}
      checked={checked}
      onChange={(e) => handleCheckboxClick(item.chunk_id, e.target.checked)}
    />
  ),
}));
jest.mock('./components/chunk-creating-modal', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('./components/document-view-switch', () => ({
  __esModule: true,
  default: () => null,
}));
jest.mock('@/components/document-preview/hooks', () => ({
  useGetDocumentUrl: () => '',
}));
jest.mock('@/pages/chunk/representation/components/claim-list', () => ({
  ClaimsPanel: () => null,
  NodeDetailPanel: () => null,
}));
jest.mock('@/components/ui/ragflow-pagination', () => ({
  RAGFlowPagination: () => null,
}));
jest.mock('@/layouts/components/app-sidebar/use-sidebar-collapse', () => ({
  useSidebarCollapse: () => ({ setCollapsed: () => {} }),
}));
jest.mock('@/ee/utils/permission-util', () => ({
  hasEditPermission: () => true,
}));

import { TooltipProvider } from '@/components/ui/tooltip';
import kbService from '@/services/knowledge-service';
import Chunk from './index';

const service = kbService as unknown as Record<
  'chunkList' | 'rmChunk' | 'switchChunk',
  jest.Mock
>;

const ALL_CHUNKS = ['alpha', 'beta'];

function renderPage() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <MemoryRouter initialEntries={['/chunk?id=kb-1&doc_id=doc-1']}>
        <TooltipProvider>
          <Chunk />
        </TooltipProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const search = (value: string) =>
  fireEvent.change(screen.getByRole('textbox'), { target: { value } });

const waitForHidden = (id: string) =>
  waitFor(() => expect(screen.queryByLabelText(id)).not.toBeInTheDocument(), {
    timeout: 3000,
  });

describe('Chunk page bulk actions', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    service.chunkList.mockImplementation(
      async ({ keywords = '' }: { keywords?: string }) => {
        const chunks = ALL_CHUNKS.filter((id) => id.includes(keywords));
        return {
          data: {
            code: 0,
            data: {
              chunks: chunks.map((id) => ({ chunk_id: id })),
              total: chunks.length,
              doc: { name: 'manual.pdf' },
            },
          },
        };
      },
    );
    service.rmChunk.mockResolvedValue({ data: { code: 0 } });
    service.switchChunk.mockResolvedValue({ data: { code: 0 } });
  });

  // The old rows stay on screen until the debounced search returns, so a chunk
  // can be checked before or after typing.
  it.each(['before typing', 'before the results arrive'])(
    'deletes only the visible chunk when another was checked %s',
    async (moment) => {
      renderPage();
      const alpha = await screen.findByLabelText('alpha');

      if (moment === 'before typing') fireEvent.click(alpha);
      search('beta');
      if (moment !== 'before typing') fireEvent.click(alpha);
      await waitForHidden('alpha');

      fireEvent.click(screen.getByLabelText('beta'));
      fireEvent.click(screen.getByRole('button', { name: 'chunk.delete' }));

      await waitFor(() => expect(service.rmChunk).toHaveBeenCalledTimes(1));
      expect(service.rmChunk.mock.calls[0][0].chunkIds).toEqual(['beta']);
    },
  );

  it('disables only the visible chunk', async () => {
    renderPage();
    fireEvent.click(await screen.findByLabelText('alpha'));
    search('beta');
    await waitForHidden('alpha');

    fireEvent.click(screen.getByLabelText('beta'));
    fireEvent.click(screen.getByRole('button', { name: 'chunk.disable' }));

    await waitFor(() => expect(service.switchChunk).toHaveBeenCalledTimes(1));
    expect(service.switchChunk.mock.calls[0][0].chunk_ids).toEqual(['beta']);
  });

  it('offers no bulk action when every checked chunk is hidden', async () => {
    renderPage();
    fireEvent.click(await screen.findByLabelText('alpha'));
    search('beta');
    await waitForHidden('alpha');

    expect(
      screen.queryByRole('button', { name: 'chunk.delete' }),
    ).not.toBeInTheDocument();
  });

  it('deletes every checked chunk when all are visible', async () => {
    renderPage();
    fireEvent.click(await screen.findByLabelText('alpha'));
    fireEvent.click(screen.getByLabelText('beta'));
    fireEvent.click(screen.getByRole('button', { name: 'chunk.delete' }));

    await waitFor(() => expect(service.rmChunk).toHaveBeenCalledTimes(1));
    expect(service.rmChunk.mock.calls[0][0].chunkIds).toEqual(ALL_CHUNKS);
  });
});
