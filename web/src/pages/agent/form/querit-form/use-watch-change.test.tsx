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

import { act, renderHook, waitFor } from '@testing-library/react';
import { StrictMode } from 'react';
import { useForm } from 'react-hook-form';
import { useWatchFormChange } from './use-watch-change';

const mockUpdateNodeForm = jest.fn();

jest.mock('../../store', () => ({
  __esModule: true,
  default: (selector: (state: Record<string, unknown>) => unknown) =>
    selector({ updateNodeForm: mockUpdateNodeForm }),
}));

const validValues = {
  api_key: '',
  query: 'begin.query',
  count: 10,
  chunks_per_doc: 3,
  site_include: [],
  site_exclude: [],
  time_range: '',
  country_include: [],
  language_include: [],
};

function useQueritFormWatcher(defaultValues: Record<string, unknown>) {
  const form = useForm({ defaultValues });
  useWatchFormChange('querit:0', form);
  return form;
}

describe('useWatchFormChange', () => {
  beforeEach(() => {
    mockUpdateNodeForm.mockClear();
  });

  it('skips the initial write and normalizes subsequent valid edits', async () => {
    const { result } = renderHook(() =>
      useQueritFormWatcher({
        ...validValues,
        count: '5',
        chunks_per_doc: '2',
        site_include: [{ value: ' docs.example.com ' }],
      }),
    );

    expect(mockUpdateNodeForm).not.toHaveBeenCalled();

    act(() => {
      result.current.setValue('count', '6');
    });

    await waitFor(() => {
      expect(mockUpdateNodeForm).toHaveBeenCalledWith(
        'querit:0',
        expect.objectContaining({
          count: 6,
          chunks_per_doc: 2,
          site_include: ['docs.example.com'],
        }),
      );
    });
  });

  it('does not write an invalid initial form to the Canvas node', async () => {
    renderHook(() =>
      useQueritFormWatcher({
        ...validValues,
        count: 0,
      }),
    );

    await act(async () => {
      await Promise.resolve();
    });

    expect(mockUpdateNodeForm).not.toHaveBeenCalled();
  });

  it('does not write a valid initial form in Strict Mode', async () => {
    renderHook(() => useQueritFormWatcher(validValues), {
      wrapper: StrictMode,
    });

    await act(async () => {
      await Promise.resolve();
    });

    expect(mockUpdateNodeForm).not.toHaveBeenCalled();
  });

  it('does not overwrite the last valid state after an invalid edit', async () => {
    const { result } = renderHook(() => useQueritFormWatcher(validValues));

    act(() => {
      result.current.setValue('count', 5);
    });

    await waitFor(() => {
      expect(mockUpdateNodeForm).toHaveBeenCalled();
    });
    mockUpdateNodeForm.mockClear();

    act(() => {
      result.current.setValue('time_range', 'last week');
    });

    await act(async () => {
      await Promise.resolve();
    });

    expect(mockUpdateNodeForm).not.toHaveBeenCalled();
  });
});
