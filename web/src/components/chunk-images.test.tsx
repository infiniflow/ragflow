import { useAuthenticatedImageUrl } from '@/components/image';
import { act, fireEvent, render, screen } from '@testing-library/react';
import { ChunkImages } from './chunk-images';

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
  expect(container.textContent).toBe('图😊文');
});
