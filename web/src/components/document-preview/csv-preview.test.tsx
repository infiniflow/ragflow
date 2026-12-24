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

import request from '@/utils/request';
import { render, waitFor } from '@testing-library/react';
import CSVFileViewer from './csv-preview';

jest.mock('@/utils/request', () => ({ __esModule: true, default: jest.fn() }));
jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: { error: jest.fn() },
}));
jest.mock('@/components/ui/spin', () => ({ Spin: () => null }));
jest.mock('@/utils/file-util', () => ({
  decodeBlobText: async (text: string) => text,
}));

const OriginalResizeObserver = globalThis.ResizeObserver;

beforeAll(() => {
  globalThis.ResizeObserver = jest.fn().mockImplementation(() => ({
    observe: jest.fn(),
    disconnect: jest.fn(),
  }));
});

afterAll(() => {
  globalThis.ResizeObserver = OriginalResizeObserver;
});

it('keeps the widest row in a large CSV even outside the visible window', async () => {
  const csv = 'id,name\n' + '1,Ada\n'.repeat(150_000) + '2,Lin,extra';
  jest.mocked(request).mockResolvedValueOnce({ data: csv } as never);
  const { container } = render(<CSVFileViewer url="/large.csv" />);
  await waitFor(() => {
    expect(container.querySelectorAll('.sticky .table-cell')).toHaveLength(3);
  });
});
