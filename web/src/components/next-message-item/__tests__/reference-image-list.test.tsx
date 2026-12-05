import { buildDocumentImageUrl } from '@/components/image';
import { fireEvent, render, screen } from '@testing-library/react';
import { ReferenceImageList } from '../reference-image-list';

type PropsWithChildren = import('react').PropsWithChildren;
type IReferenceChunk = import('@/interfaces/database/chat').IReferenceChunk;

jest.mock('@/components/file-icon', () => () => null);
jest.mock('@/components/image', () => ({
  __esModule: true,
  default: ({ label }: { label: string }) => (
    <div role="img" aria-label={label} />
  ),
  buildDocumentImageUrl: jest.fn(() => '/image'),
  useAuthenticatedImageUrl: () => ({ src: 'blob:reference-image' }),
}));
jest.mock('@/components/pdf-drawer', () => ({
  __esModule: true,
  default: ({ documentId }: { documentId: string }) => (
    <div role="dialog">{documentId}</div>
  ),
}));
jest.mock('@/components/ui/carousel', () => ({
  Carousel: ({ children }: PropsWithChildren) => <>{children}</>,
  CarouselContent: ({ children }: PropsWithChildren) => <>{children}</>,
  CarouselItem: ({ children }: PropsWithChildren) => <>{children}</>,
  CarouselNext: () => null,
  CarouselPrevious: () => null,
}));
jest.mock('react-photo-view', () => ({
  PhotoProvider: ({ children }: PropsWithChildren) => <>{children}</>,
  PhotoView: ({ children }: PropsWithChildren) => (
    <div data-testid="photo-view">{children}</div>
  ),
}));

beforeEach(() => {
  jest.clearAllMocks();
});

function chunk(overrides: Partial<IReferenceChunk> = {}): IReferenceChunk {
  return {
    id: 'chunk',
    content: null,
    document_id: 'policy-doc',
    document_name: 'Leave policy.pdf',
    dataset_id: 'hr-dataset',
    image_id: '',
    positions: [],
    similarity: 1,
    vector_similarity: 1,
    term_similarity: 1,
    ...overrides,
  };
}

it('shows one document preview button for text-only citations of the same file', () => {
  render(
    <ReferenceImageList
      messageContent="Leave policy [ID:0] [ID:1]"
      referenceChunks={[chunk(), chunk({ id: 'second-chunk' })]}
    />,
  );

  expect(screen.queryByRole('img')).not.toBeInTheDocument();
  expect(buildDocumentImageUrl).not.toHaveBeenCalled();
  expect(screen.getAllByRole('button')).toHaveLength(1);
  fireEvent.click(screen.getByRole('button', { name: 'Leave policy.pdf' }));
  expect(screen.getByRole('dialog')).toHaveTextContent('policy-doc');
});

it.each([
  ['html', ''],
  ['htm', ''],
  ['html', 'excerpt'],
  ['htm', 'excerpt'],
])('disables the .%s document preview (image ID: %s)', (ext, imageId) => {
  const documentName = `Employee leave policy.${ext}`;
  render(
    <ReferenceImageList
      messageContent="Source [ID:0]"
      referenceChunks={[
        chunk({ document_name: documentName, image_id: imageId }),
      ]}
    />,
  );
  const button = screen.getByRole('button', { name: documentName });
  expect(button).toBeDisabled();
  expect(screen.getByTitle(documentName)).toBeInTheDocument();
  if (imageId) {
    const photo = screen.getByTestId('photo-view');
    expect(photo).toContainElement(screen.getByRole('img'));
    expect(photo).not.toContainElement(button);
  }
});

it('opens a cited JSON document without a thumbnail', () => {
  render(
    <ReferenceImageList
      messageContent="Source [ID:0]"
      referenceChunks={[chunk({ document_name: 'Policy.json' })]}
    />,
  );

  fireEvent.click(screen.getByRole('button', { name: 'Policy.json' }));
  expect(screen.getByRole('dialog')).toHaveTextContent('policy-doc');
});

it('resolves Agent citations by chunk ID with array-valued dataset IDs', () => {
  render(
    <ReferenceImageList
      messageContent="Sources [ID:abc2] [ID:abc3] [ID:abc1]"
      referenceChunks={{
        first: chunk({ id: 'abc1', dataset_id: ['hr-dataset'] }),
        second: chunk({
          id: 'abc2',
          document_id: 'staff-doc',
          document_name: 'Staff guide.pdf',
          dataset_id: [],
          kb_id: ['hr-dataset'],
        }),
        web: chunk({
          id: 'abc3',
          document_id: 'https://example.com',
          document_name: 'Web article',
          dataset_id: [],
          kb_id: [],
        }),
      }}
    />,
  );

  expect(
    screen
      .getAllByRole('button')
      .map((button) => button.getAttribute('aria-label')),
  ).toEqual(['Staff guide.pdf', 'Leave policy.pdf']);
});

it('keeps cited thumbnails and adds a button only for other cited files without images', () => {
  render(
    <ReferenceImageList
      messageContent="Sources [ID:0] [ID:1] [ID:2] [ID:3]"
      referenceChunks={[
        chunk(),
        chunk({ image_id: 'policy-image' }),
        chunk({ document_id: 'staff-doc', document_name: 'Staff guide.pdf' }),
        chunk({
          dataset_id: '',
          document_id: 'https://example.com',
          document_name: 'Web article',
        }),
        chunk({ document_id: 'unused-doc', document_name: 'Unused.pdf' }),
      ]}
    />,
  );

  expect(screen.getAllByRole('img')).toHaveLength(1);
  expect(screen.getByRole('img', { name: '[2]' })).toBeInTheDocument();
  expect(screen.getAllByRole('button')).toHaveLength(2);
  expect(
    screen.getByRole('button', { name: 'Staff guide.pdf' }),
  ).toBeInTheDocument();
});
