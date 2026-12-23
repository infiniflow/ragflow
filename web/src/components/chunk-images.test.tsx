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

import { useAuthenticatedImageUrl } from '@/components/image';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { ReferenceImageList } from './next-message-item/reference-image-list';

import { ChunkImages } from './chunk-images';

jest.mock('@/components/pdf-drawer', () => ({}));
jest.mock('@/components/ui/carousel', () => ({}));
jest.mock('@/components/file-icon', () => ({}));
jest.mock('@/hooks/common-hooks', () => ({}));
jest.mock('@/utils/chat', () => jest.requireActual('@/utils/citation-utils'));
jest.mock('@/utils/common-util', () => ({}));
jest.mock('@/components/image', () => ({
  useAuthenticatedImageUrl: jest.fn(),
  buildDocumentImageUrl: (id: string) => '/image/' + id,
}));
jest.mock('react-i18next', () => ({
  useTranslation: () => ({ t: (key: string) => key }),
}));
jest.mock('react-photo-view', () => ({
  PhotoProvider: 'div',
  PhotoView: 'div',
}));

it('defers authenticated images until visible and expands thumbnails in batches', () => {
  const callbacks: IntersectionObserverCallback[] = [];
  const original = globalThis.IntersectionObserver;
  globalThis.IntersectionObserver = jest.fn((callback) => {
    callbacks.push(callback);
    return { observe: jest.fn(), disconnect: jest.fn() };
  }) as unknown as typeof IntersectionObserver;
  try {
    const load = jest.mocked(useAuthenticatedImageUrl);
    load.mockImplementation((url) => ({ src: url || '', status: 'ready' }));
    const refs = Array.from({ length: 6 }, (_, i) => ({
      image_id: String(i),
      text_offset: 0,
    }));
    render(
      <ChunkImages
        showExcerpt
        refs={refs}
        content="body"
        documentId="doc"
        chunkId="chunk"
      />,
    );
    expect(load.mock.calls.some(([url]) => !!url)).toBe(false);
    expect(callbacks).toHaveLength(4);
    act(() =>
      callbacks[0](
        [{ isIntersecting: true } as IntersectionObserverEntry],
        {} as IntersectionObserver,
      ),
    );
    expect(screen.getByRole('img').getAttribute('src')).toBe('/image/0');
    fireEvent.click(screen.getByText('common.viewMore'));
    expect(callbacks).toHaveLength(6);
  } finally {
    globalThis.IntersectionObserver = original;
  }
});

it('renders referenced images at Unicode offsets in reading order', () => {
  const load = jest.mocked(useAuthenticatedImageUrl);
  load.mockImplementation((url) => ({ src: url || '', status: 'ready' }));
  const { container } = render(
    <ChunkImages
      documentId="doc"
      chunkId="chunk"
      content="图😊文"
      refs={[
        { text_offset: 2, image_id: '2', caption: 'second' },
        { text_offset: 1, image_id: '1', caption: 'first' },
        { text_offset: 2, image_id: '3', caption: 'third' },
      ]}
    />,
  );
  const images = screen.getAllByRole('img');
  expect(images.map((image) => image.getAttribute('alt'))).toEqual([
    'first',
    'second',
    'third',
  ]);
  expect(
    images[1].closest('figure')?.parentElement?.previousSibling?.textContent,
  ).toBe('😊');
  expect(container.textContent).toBe('图first😊secondthird文');
});

it('preserves rendered tables when a cell references an image', () => {
  jest
    .mocked(useAuthenticatedImageUrl)
    .mockImplementation((url) => ({ src: url || '', status: 'ready' }));
  render(
    <ChunkImages
      content="<table><tr><td>cell</td></tr></table>"
      refs={[
        {
          image_id: 'cell-image',
          text_offset: 12,
          row_index: 0,
          column_index: 0,
        },
      ]}
      documentId="doc"
      chunkId="chunk"
    >
      <table>
        <tbody>
          <tr>
            <td>cell</td>
          </tr>
        </tbody>
      </table>
    </ChunkImages>,
  );
  expect(screen.getByRole('cell').textContent).toBe('cell');
  expect(screen.getByRole('img').getAttribute('src')).toBe('/image/cell-image');
});

it.each([
  ['no citations', 0],
  ['only [ID:0]', 1],
] as const)(
  'shows images for cited chunks only in %s',
  (messageContent, count) => {
    jest
      .mocked(useAuthenticatedImageUrl)
      .mockImplementation((url) => ({ src: url || '', status: 'ready' }));
    const chunks = ['first', 'unused'].map((id) => ({
      id,
      document_id: id,
      document_name: id,
      image_refs: [{ image_id: id, text_offset: 0 }],
    })) as import('@/interfaces/database/chat').IReferenceChunk[];
    render(
      <ReferenceImageList
        referenceChunks={chunks}
        messageContent={messageContent}
      />,
    );
    expect(screen.queryAllByRole('img')).toHaveLength(count);
    expect(screen.queryByText('unused')).toBeNull();
  },
);

it('shows an unavailable figure when the browser cannot decode the response', () => {
  jest
    .mocked(useAuthenticatedImageUrl)
    .mockReturnValue({ src: 'blob:invalid', status: 'ready' });
  render(
    <ChunkImages
      content="body"
      refs={[{ image_id: 'bad', text_offset: 0 }]}
      documentId="doc"
      chunkId="chunk"
    />,
  );
  fireEvent.error(screen.getByRole('img'));
  expect(screen.getByText('chunk.figureUnavailable')).toBeTruthy();
  expect(screen.queryByRole('img')).toBeNull();
});

it('keeps the expanded table in a scroll container', () => {
  jest
    .mocked(useAuthenticatedImageUrl)
    .mockReturnValue({ src: '/image', status: 'ready' });
  render(
    <ChunkImages
      showExcerpt
      content="<table><tr><td>data</td></tr></table>"
      refs={[{ image_id: 'fig', text_offset: 0 }]}
      documentId="doc"
      chunkId="chunk"
    >
      <table>
        <tbody>
          <tr>
            <td>excerpt</td>
          </tr>
        </tbody>
      </table>
    </ChunkImages>,
  );
  expect(screen.getByRole('cell').textContent).toBe('excerpt');
  const details = screen
    .getByText('chunk.fullFigureContent')
    .closest('details')!;
  details.open = true;
  fireEvent(details, new Event('toggle'));
  expect(screen.getByRole('table').closest('.overflow-x-auto')).not.toBeNull();
  expect(screen.getByRole('cell').textContent).toBe('data');
  expect(screen.getAllByRole('img')).toHaveLength(1);
  details.open = false;
  fireEvent(details, new Event('toggle'));
  expect(screen.getByRole('cell').textContent).toBe('excerpt');
});

it('prioritizes the matched image in chat without reordering the original references', () => {
  jest
    .mocked(useAuthenticatedImageUrl)
    .mockImplementation((url) => ({ src: url || '', status: 'ready' }));
  const refs = [
    { image_id: 'a', text_offset: 0 },
    { image_id: 'b', text_offset: 2, match_rank: 2 },
    { image_id: 'c', text_offset: 3, match_rank: 1 },
  ];
  const chunks = [
    { id: 'chunk', document_id: 'doc', image_refs: refs },
  ] as import('@/interfaces/database/chat').IReferenceChunk[];
  render(
    <ReferenceImageList referenceChunks={chunks} messageContent="see [ID:0]" />,
  );
  expect(
    screen.getAllByRole('img').map((img) => img.getAttribute('src')),
  ).toEqual(['/image/c', '/image/b', '/image/a']);
  expect(refs[0].image_id).toBe('a');
});
