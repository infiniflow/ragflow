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
import { renderHook } from '@testing-library/react';

import { useListProviderModels } from '../use-llm-request';

const mockRequest = jest.fn();

jest.mock('@/utils/next-request', () => ({
  __esModule: true,
  default: (...args: unknown[]) => mockRequest(...args),
}));

function renderListProviderModels() {
  const queryClient = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  });
  return renderHook(() => useListProviderModels(), {
    wrapper: ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    ),
  }).result.current.listProviderModels;
}

describe('useListProviderModels', () => {
  beforeEach(() => {
    mockRequest.mockReset().mockResolvedValue({ data: { code: 0, data: [] } });
  });

  it.each([
    ['a string key', 'draft-key', 'draft-key'],
    ['an object key', { auth_mode: 'x' }, '{"auth_mode":"x"}'],
    ['an empty key', '', ''],
  ])('sends %s in the request body', async (_name, apiKey, expected) => {
    await renderListProviderModels()({
      provider_name: 'OpenAI',
      api_key: apiKey,
      base_url: 'http://models.example/v1',
      region: 'default',
      skipGlobalErrorNotification: true,
    });

    expect(mockRequest).toHaveBeenCalledTimes(1);
    const config = mockRequest.mock.calls[0][0];
    expect(config).toMatchObject({
      method: 'post',
      data: {
        api_key: expected,
        base_url: 'http://models.example/v1',
        region: 'default',
      },
      skipGlobalErrorNotification: true,
    });
    expect(config.url).toMatch(/\/providers\/OpenAI\/models$/);
    expect(config.params).toBeUndefined();
  });

  it('lists a saved instance without sending a key', async () => {
    await renderListProviderModels()({
      provider_name: 'OpenAI',
      api_key: 'draft-key',
      use_saved_credentials: true,
      instance_name: 'default',
    });

    expect(mockRequest).toHaveBeenCalledTimes(1);
    const config = mockRequest.mock.calls[0][0];
    expect(config.method).toBe('get');
    expect(config.params).toEqual({
      use_saved_credentials: 'true',
      instance_name: 'default',
    });
    expect(JSON.stringify(config)).not.toContain('draft-key');
  });
});
