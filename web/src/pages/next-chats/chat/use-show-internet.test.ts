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

import { renderHook } from '@testing-library/react';
import { WebSearchProvider } from '@/constants/chat';
import { useShowInternet } from './use-show-internet';

const mockFetchChat = jest.fn();
jest.mock('@/hooks/use-chat-request', () => ({
  useFetchChat: () => mockFetchChat(),
}));

describe('saved provider Internet visibility', () => {
  it('follows reloaded keyless AnySearch settings and a cleared selection', () => {
    mockFetchChat.mockReturnValue({
      data: {
        prompt_config: {
          web_search_provider: WebSearchProvider.AnySearch,
          anysearch_api_key: '',
        },
      },
    });
    const { result, rerender } = renderHook(useShowInternet);
    expect(result.current).toBe(true);

    mockFetchChat.mockReturnValue({
      data: {
        prompt_config: {
          web_search_provider: '',
          anysearch_api_key: 'retained-key',
          tavily_api_key: 'retained-other-key',
        },
      },
    });
    rerender();
    expect(result.current).toBe(false);
  });

  it('hides Internet until saved settings arrive', () => {
    mockFetchChat.mockReturnValue({ data: undefined });
    expect(renderHook(useShowInternet).result.current).toBe(false);
  });
});
