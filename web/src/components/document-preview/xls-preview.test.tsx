import { act, render, screen, waitFor } from '@testing-library/react';
import { ExcelCsvPreviewer } from './excel-preview';
import { useFetchExcel } from './hooks';
import { usePreviewFile } from './use-preview-file';

jest.mock('./hooks', () => ({ useFetchExcel: jest.fn(() => ({})) }));
jest.mock('./use-preview-file', () => ({ usePreviewFile: jest.fn() }));
jest.mock('./preview-feedback', () => ({
  PreviewError: () => null,
  PreviewLoading: () => null,
}));

it('opens XLS bytes in the local read-only viewer only after its own ready event', async () => {
  const bytes = new ArrayBuffer(16);
  jest
    .mocked(usePreviewFile)
    .mockReturnValue({ data: bytes, error: '', loading: false });
  render(<ExcelCsvPreviewer fileType="xls" url="/preview" />);
  const frame = screen.getByTitle('Excel') as HTMLIFrameElement;
  const post = jest
    .spyOn(frame.contentWindow!, 'postMessage')
    .mockImplementation(() => {});
  const origin = window.location.origin;
  const ready = (source: Window) =>
    act(() => {
      window.dispatchEvent(
        new MessageEvent('message', {
          data: { type: 'document:ready' },
          origin,
          source,
        }),
      );
    });
  ready(window);
  expect(post).not.toHaveBeenCalled();
  ready(frame.contentWindow!);
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      expect.objectContaining({
        type: 'document:open-buffer',
        payload: expect.objectContaining({ buffer: bytes, readonly: true }),
      }),
      origin,
    ),
  );
  expect(useFetchExcel).not.toHaveBeenCalled();
});
