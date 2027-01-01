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

import { act, render, screen, waitFor } from '@testing-library/react';
import { Blob as NodeBlob } from 'node:buffer';
import CSVFileViewer from './csv-preview';

const mockRequest = jest.fn();
jest.mock('@/utils/request', () => ({
  __esModule: true,
  default: (...args: unknown[]) => mockRequest(...args),
}));

const OriginalResizeObserver = globalThis.ResizeObserver;
const OriginalBlob = globalThis.Blob;
beforeAll(() => {
  // jsdom's Blob lacks arrayBuffer(), which the preview uses to decode the file.
  Object.defineProperty(globalThis, 'Blob', { value: NodeBlob });
  globalThis.ResizeObserver = jest.fn().mockImplementation(() => ({
    observe: jest.fn(),
    disconnect: jest.fn(),
  }));
});
afterAll(() => {
  Object.defineProperty(globalThis, 'Blob', { value: OriginalBlob });
  globalThis.ResizeObserver = OriginalResizeObserver;
});

it('keeps the selected CSV when an earlier download finishes last', async () => {
  let finish!: (response: { data: Blob }) => void;
  const pending = new Promise((resolve) => {
    finish = resolve;
  });
  mockRequest.mockReturnValueOnce(pending).mockResolvedValueOnce({
    data: new Blob(['name\ncurrent']),
  });
  const { rerender } = render(<CSVFileViewer url="/old.csv" />);
  rerender(<CSVFileViewer url="/current.csv" />);
  await screen.findAllByText('current');

  await act(async () => {
    finish({ data: new Blob(['name\nprevious']) });
    await pending;
  });

  expect(screen.queryAllByText('previous')).toHaveLength(0);
  expect(screen.getAllByText('current').length).toBeGreaterThan(0);
});

it('previews TSV fields containing commas as single cells', async () => {
  mockRequest.mockResolvedValue({
    data: new Blob(['city, region\tname\nParis, France\tLouvre']),
  });
  render(<CSVFileViewer url="/documents/tsv/preview" fileType="tsv" />);

  for (const text of ['city, region', 'Paris, France', 'Louvre']) {
    const matches = await screen.findAllByText(text);
    expect(matches.some((cell) => !cell.closest('[aria-hidden="true"]'))).toBe(
      true,
    );
  }
});

it('renders an empty TSV without a header row to measure', async () => {
  mockRequest.mockResolvedValue({ data: new Blob([]) });
  const { container } = render(
    <CSVFileViewer url="/documents/empty/preview" fileType="tsv" />,
  );

  await waitFor(() => expect(container.querySelector('.table')).not.toBeNull());
  expect(container.querySelectorAll('.table-cell')).toHaveLength(0);
});
