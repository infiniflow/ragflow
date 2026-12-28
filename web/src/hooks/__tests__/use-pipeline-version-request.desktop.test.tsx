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

jest.mock('@/constants/build-target', () => ({
  IS_DESKTOP_BUILD: true,
}));

const mockListAgentVersions = jest.fn();
jest.mock('@/services/agent-service', () => ({
  __esModule: true,
  default: {
    listAgentVersions: (...args: unknown[]) => mockListAgentVersions(...args),
  },
}));

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook } from '@testing-library/react';
import { useFetchPipelineVersionCatalog } from '../use-pipeline-version-request';

const wrapper = ({ children }: any) => (
  <QueryClientProvider client={new QueryClient()}>
    {children}
  </QueryClientProvider>
);

describe('desktop pipeline version catalog', () => {
  it('does not request /agents/versions', async () => {
    const { result } = renderHook(
      () => useFetchPipelineVersionCatalog(true, 'user-1'),
      { wrapper },
    );
    expect(mockListAgentVersions).not.toHaveBeenCalled();
    expect(result.current.data).toEqual([]);
    expect(result.current.loading).toBe(false);
  });
});
