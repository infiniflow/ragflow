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
import { useForm } from 'react-hook-form';
import { useQueritAgentFormChange } from './use-watch-change';

const mockUpdateAgentToolById = jest.fn();
const agentNode = { id: 'agent:0' };

jest.mock('../../../store', () => ({
  __esModule: true,
  default: (selector: (state: Record<string, unknown>) => unknown) =>
    selector({
      clickedToolId: 'querit:0',
      clickedNodeId: 'agent:0',
      findUpstreamNodeById: () => agentNode,
      updateAgentToolById: mockUpdateAgentToolById,
    }),
}));

const validValues = {
  api_key: '',
  count: 10,
  chunks_per_doc: 3,
  site_include: [],
  site_exclude: [],
  time_range: '',
  country_include: [],
  language_include: [],
};

function useQueritAgentFormWatcher() {
  const form = useForm<Record<string, any>>({ defaultValues: validValues });
  useQueritAgentFormChange(form);
  return form;
}

describe('useQueritAgentFormChange', () => {
  beforeEach(() => {
    mockUpdateAgentToolById.mockClear();
  });

  it('does not write untouched initial values to the Agent node', async () => {
    renderHook(() => useQueritAgentFormWatcher());

    await act(async () => {
      await Promise.resolve();
    });

    expect(mockUpdateAgentToolById).not.toHaveBeenCalled();
  });

  it('writes normalized valid edits without a query', async () => {
    const { result } = renderHook(() => useQueritAgentFormWatcher());

    act(() => {
      result.current.setValue(
        'site_include',
        [{ value: ' docs.example.com ' }],
        { shouldDirty: true },
      );
      result.current.setValue('count', '5', { shouldDirty: true });
    });

    await waitFor(() => {
      expect(mockUpdateAgentToolById).toHaveBeenLastCalledWith(
        agentNode,
        'querit:0',
        {
          params: expect.objectContaining({
            count: 5,
            site_include: ['docs.example.com'],
          }),
        },
      );
    });

    const persistedParams =
      mockUpdateAgentToolById.mock.calls.at(-1)?.[2]?.params;
    expect(persistedParams).not.toHaveProperty('query');
  });

  it('does not overwrite Agent tool params after an invalid edit', async () => {
    const { result } = renderHook(() => useQueritAgentFormWatcher());

    act(() => {
      result.current.setValue('time_range', 'last week', {
        shouldDirty: true,
      });
    });

    await act(async () => {
      await Promise.resolve();
    });

    expect(mockUpdateAgentToolById).not.toHaveBeenCalled();
  });
});
