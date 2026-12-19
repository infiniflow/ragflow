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
import { act, renderHook } from '@testing-library/react';

import { LLMFactory } from '@/constants/llm';
import llmService from '@/services/llm-service';

import { useListProviderModels } from './use-llm-request';

jest.mock('@/services/llm-service', () => ({
  __esModule: true,
  default: {
    listProviderModels: jest.fn(),
    listProviderModelsWithCredentials: jest.fn(),
  },
}));

const mockedService = llmService as unknown as {
  listProviderModels: jest.Mock;
  listProviderModelsWithCredentials: jest.Mock;
};

const wrapper = ({ children }: { children: React.ReactNode }) => (
  <QueryClientProvider client={new QueryClient()}>
    {children}
  </QueryClientProvider>
);

describe('useListProviderModels', () => {
  beforeEach(() => {
    mockedService.listProviderModels.mockReset();
    mockedService.listProviderModelsWithCredentials.mockReset();
    mockedService.listProviderModels.mockResolvedValue({ data: { code: 0 } });
    mockedService.listProviderModelsWithCredentials.mockResolvedValue({
      data: { code: 0 },
    });
  });

  it('sends unsaved Google Cloud credentials in a POST body, not the URL', async () => {
    const { result } = renderHook(() => useListProviderModels(), { wrapper });
    const apiKey = {
      google_project_id: 'project-1',
      google_region: 'europe-west4',
      google_service_account_key: 'fake-key',
    };

    await act(async () => {
      await result.current.listProviderModels({
        provider_name: LLMFactory.GoogleCloud,
        api_key: apiKey,
      } as never);
    });

    expect(mockedService.listProviderModels).not.toHaveBeenCalled();
    const [config] =
      mockedService.listProviderModelsWithCredentials.mock.calls[0];
    expect(config.data.api_key).toEqual(apiKey);
    expect(config.params).toBeUndefined();
  });

  it('keeps saved Google Cloud credentials on the GET request', async () => {
    const { result } = renderHook(() => useListProviderModels(), { wrapper });

    await act(async () => {
      await result.current.listProviderModels({
        provider_name: LLMFactory.GoogleCloud,
        use_saved_credentials: true,
        instance_id: 'instance-1',
        provider_id: 'provider-1',
      } as never);
    });

    expect(
      mockedService.listProviderModelsWithCredentials,
    ).not.toHaveBeenCalled();
    const [config] = mockedService.listProviderModels.mock.calls[0];
    expect(config.params.use_saved_credentials).toBe('true');
    expect(JSON.stringify(config.params)).not.toContain('service_account');
  });
});
