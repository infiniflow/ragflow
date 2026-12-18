import request from '@/utils/request';
import { decodeBlobText } from '@/utils/file-util';
import { act, render, screen, waitFor } from '@testing-library/react';
import { TxtPreviewer } from './txt-preview';

jest.mock('@/utils/request', () => ({
  __esModule: true,
  default: jest.fn(),
}));

jest.mock('@/utils/file-util', () => ({
  decodeBlobText: jest.fn(),
}));

jest.mock('@/components/ui/spin', () => ({
  Spin: () => <div data-testid="spin" />,
}));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn() },
}));

const MockRequest = jest.mocked(request);
const MockDecodeBlobText = jest.mocked(decodeBlobText);

const flush = async () => {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
};

beforeEach(() => {
  jest.clearAllMocks();
});

describe('TxtPreviewer', () => {
  it('ignores a stale fetch response after the url changes', async () => {
    const pendingRequests: Record<string, (value: { data: Blob }) => void> = {};
    const blobText = new WeakMap<Blob, string>();
    const makeBlob = (text: string) => {
      const blob = new Blob([text]);
      blobText.set(blob, text);
      return blob;
    };
    MockRequest.mockImplementation(
      (url: unknown) =>
        new Promise((resolve) => {
          pendingRequests[url as string] = resolve;
        }),
    );
    MockDecodeBlobText.mockImplementation(
      async (data: BlobPart) => blobText.get(data as Blob) ?? '',
    );

    const firstUrl = '/api/v1/documents/first.txt';
    const secondUrl = '/api/v1/documents/second.txt';
    const { rerender } = render(<TxtPreviewer url={firstUrl} />);
    rerender(<TxtPreviewer url={secondUrl} />);

    await act(async () => {
      pendingRequests[firstUrl]({
        data: makeBlob('first file content'),
      });
    });
    await flush();

    expect(screen.queryByText('first file content')).not.toBeInTheDocument();

    await act(async () => {
      pendingRequests[secondUrl]({
        data: makeBlob('second file content'),
      });
    });

    expect(await screen.findByText('second file content')).toBeInTheDocument();
    expect(screen.queryByText('first file content')).not.toBeInTheDocument();
  });

  it('ignores a stale text decode after the url changes', async () => {
    MockRequest.mockImplementation(async (url: unknown) => ({
      data: new Blob([url as string]),
    }));

    const pendingDecodes: Array<(text: string) => void> = [];
    MockDecodeBlobText.mockImplementation(
      () =>
        new Promise<string>((resolve) => {
          pendingDecodes.push(resolve);
        }),
    );

    const firstUrl = '/api/v1/documents/decoded-first.txt';
    const secondUrl = '/api/v1/documents/decoded-second.txt';
    const { rerender } = render(<TxtPreviewer url={firstUrl} />);
    await waitFor(() => expect(MockDecodeBlobText).toHaveBeenCalledTimes(1));

    rerender(<TxtPreviewer url={secondUrl} />);
    await waitFor(() => expect(MockDecodeBlobText).toHaveBeenCalledTimes(2));

    await act(async () => {
      pendingDecodes[1]('second decoded content');
    });
    expect(
      await screen.findByText('second decoded content'),
    ).toBeInTheDocument();

    await act(async () => {
      pendingDecodes[0]('first decoded content');
    });
    await flush();

    expect(screen.queryByText('first decoded content')).not.toBeInTheDocument();
    expect(screen.getByText('second decoded content')).toBeInTheDocument();
  });
});
