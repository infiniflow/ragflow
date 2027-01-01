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
import { act, renderHook, waitFor } from '@testing-library/react';

import {
  LlmKeys,
  useAddProviderInstance,
  useFetchInstanceModels,
  useListProviderModels,
} from '../use-llm-request';

const mockListProviderModels = jest.fn();
const mockListProviderInstances = jest.fn();
const mockAddProvider = jest.fn();
const mockAddProviderInstance = jest.fn();
const mockListInstanceModels = jest.fn();

jest.mock('@/services/llm-service', () => ({
  __esModule: true,
  default: {
    listProviderModels: (...args: unknown[]) => mockListProviderModels(...args),
    listProviderInstances: (...args: unknown[]) =>
      mockListProviderInstances(...args),
    addProvider: (...args: unknown[]) => mockAddProvider(...args),
    addProviderInstance: (...args: unknown[]) =>
      mockAddProviderInstance(...args),
    listInstanceModels: (...args: unknown[]) => mockListInstanceModels(...args),
  },
}));

describe('useListProviderModels', () => {
  it('keeps WorldRouter draft keys out of URLs and preserves saved and other provider requests', async () => {
    mockListProviderModels.mockResolvedValue({ data: { code: 0, data: [] } });
    const client = new QueryClient();
    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={client}>{children}</QueryClientProvider>
    );
    const { result } = renderHook(() => useListProviderModels(), { wrapper });
    await act(async () => {
      await result.current.listProviderModels({
        provider_name: 'WorldRouter',
        api_key: ' draft-key ',
      });
      await result.current.listProviderModels({
        provider_name: 'WorldRouter',
        use_saved_credentials: true,
        instance_name: 'saved',
      });
      await result.current.listProviderModels({
        provider_name: 'OpenAI',
        api_key: 'other-key',
      });
    });
    expect(mockListProviderModels.mock.calls.map(([config]) => config)).toEqual(
      [
        {
          provider_name: 'WorldRouter',
          params: {},
          headers: { 'X-Provider-API-Key': 'draft-key' },
        },
        {
          provider_name: 'WorldRouter',
          params: { instance_name: 'saved', use_saved_credentials: 'true' },
        },
        { provider_name: 'OpenAI', params: { api_key: 'other-key' } },
      ],
    );
  });
});

describe('useFetchInstanceModels', () => {
  it('rejects a non-zero response code as a failed snapshot', async () => {
    mockListInstanceModels.mockResolvedValue({
      data: { code: 102, data: null, message: 'failed to list models' },
    });
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    });
    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );

    const { result } = renderHook(
      () => useFetchInstanceModels('Bedrock', 'saved-instance'),
      { wrapper },
    );

    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.isSuccess).toBe(false);
  });
});

jest.mock('../use-warn-empty-model', () => ({
  useWarnEmptyModel: jest.fn(),
}));

describe('useAddProviderInstance', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockAddProvider.mockResolvedValue({ data: { code: 0, data: null } });
  });

  it('invalidates the added-model catalog after creating an instance', async () => {
    mockListProviderInstances.mockResolvedValue({
      data: { code: 0, data: [] },
    });
    mockAddProviderInstance.mockResolvedValue({
      data: { code: 0, data: null },
    });

    const queryClient = new QueryClient({
      defaultOptions: { mutations: { retry: false } },
    });
    const invalidateQueries = jest.spyOn(queryClient, 'invalidateQueries');
    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
    const { result } = renderHook(() => useAddProviderInstance(), { wrapper });

    await act(async () => {
      await result.current.addProviderInstance({
        llm_factory: 'Bedrock',
        instance_name: 'bedrock-api-key',
        api_key: {
          auth_mode: 'bedrock_api_key',
          bedrock_api_key: 'test-key',
          bedrock_region: 'us-east-1',
        },
        max_tokens: 8192,
        model_info: [
          {
            model_name: 'amazon.nova-lite-v1:0',
            model_type: ['chat'],
            max_tokens: 8192,
          },
        ],
      });
    });

    expect(invalidateQueries).toHaveBeenCalledWith({
      queryKey: LlmKeys.allModels(),
    });
  });

  // Regression: when the provider only appears in the list because another
  // user shared an instance, the caller has no owned provider row. The add must
  // still run so a sibling instance does not 404 with
  // "provider 'DeepSeek' does not exist".
  it('adds the provider when the caller owns no instance (shared only)', async () => {
    mockListProviderInstances.mockResolvedValue({
      data: {
        code: 0,
        data: [{ id: 'shared', instance_name: 'shared', is_owner: false }],
      },
    });
    mockAddProviderInstance.mockResolvedValue({
      data: { code: 0, data: null },
    });

    const queryClient = new QueryClient({
      defaultOptions: { mutations: { retry: false } },
    });
    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
    const { result } = renderHook(() => useAddProviderInstance(), { wrapper });

    await act(async () => {
      await result.current.addProviderInstance({
        llm_factory: 'DeepSeek',
        instance_name: 'my-deepseek',
        api_key: 'sk-test',
        max_tokens: 8192,
        model_info: [
          {
            model_name: 'deepseek-chat',
            model_type: ['chat'],
            max_tokens: 8192,
          },
        ],
      });
    });

    expect(mockAddProvider).toHaveBeenCalledWith({ provider_name: 'DeepSeek' });
    expect(mockAddProviderInstance).toHaveBeenCalled();
  });

  it('skips adding the provider when the caller already owns an instance', async () => {
    mockListProviderInstances.mockResolvedValue({
      data: {
        code: 0,
        data: [{ id: 'mine', instance_name: 'mine', is_owner: true }],
      },
    });
    mockAddProviderInstance.mockResolvedValue({
      data: { code: 0, data: null },
    });

    const queryClient = new QueryClient({
      defaultOptions: { mutations: { retry: false } },
    });
    const wrapper = ({ children }: { children: React.ReactNode }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
    const { result } = renderHook(() => useAddProviderInstance(), { wrapper });

    await act(async () => {
      await result.current.addProviderInstance({
        llm_factory: 'DeepSeek',
        instance_name: 'another-deepseek',
        api_key: 'sk-test',
        max_tokens: 8192,
        model_info: [
          {
            model_name: 'deepseek-chat',
            model_type: ['chat'],
            max_tokens: 8192,
          },
        ],
      });
    });

    expect(mockAddProvider).not.toHaveBeenCalled();
    expect(mockAddProviderInstance).toHaveBeenCalled();
  });
});
