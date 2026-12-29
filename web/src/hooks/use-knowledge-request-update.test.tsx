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
import { useUpdateKnowledge } from './use-knowledge-request';

const mockUpdateKb = jest.fn();

jest.mock('@/services/knowledge-service', () => ({
  __esModule: true,
  updateKb: (...args: unknown[]) => mockUpdateKb(...args),
  default: {},
}));

// route-hook (imported by the hook chain) pulls in the app shell — routes
// constructs a browser router at module scope, which jsdom cannot survive.
jest.mock('@/routes', () => ({ Routes: {} }));

function createWrapper() {
  const queryClient = new QueryClient({
    defaultOptions: { mutations: { retry: false } },
  });
  // `any` on purpose: files with jest.mock go through esbuild-jest's babel
  // pass, which cannot strip imported bindings used as type annotations.
  return function Wrapper({ children }: { children?: any }) {
    return (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
  };
}

describe('useUpdateKnowledge', () => {
  const originalWindowName = window.name;

  beforeEach(() => {
    mockUpdateKb.mockClear();
    mockUpdateKb.mockResolvedValue({ data: { code: 0, data: {} } });
    window.name = '';
  });

  afterEach(() => {
    window.name = originalWindowName;
  });

  it('does not leak global window.name when name is omitted', async () => {
    window.name = 'opener-window-name';
    const { result } = renderHook(() => useUpdateKnowledge(), {
      wrapper: createWrapper(),
    });

    await result.current.saveKnowledgeConfiguration({
      kb_id: 'kb-1',
      description: 'Updated description',
    });

    expect(mockUpdateKb).toHaveBeenCalledTimes(1);
    const [datasetId, body] = mockUpdateKb.mock.calls[0];
    expect(datasetId).toBe('kb-1');
    expect(body.name).toBeUndefined();
    expect(JSON.parse(JSON.stringify(body))).not.toHaveProperty('name');
  });

  it('does not send an empty string name when window.name is empty and name is omitted', async () => {
    window.name = '';
    const { result } = renderHook(() => useUpdateKnowledge(), {
      wrapper: createWrapper(),
    });

    await result.current.saveKnowledgeConfiguration({
      kb_id: 'kb-1',
      description: 'Updated description',
    });

    expect(mockUpdateKb).toHaveBeenCalledTimes(1);
    const [, body] = mockUpdateKb.mock.calls[0];
    expect(body.name).toBeUndefined();
    expect(JSON.parse(JSON.stringify(body))).not.toHaveProperty('name');
  });

  it('forwards explicit name when provided', async () => {
    window.name = 'opener-window-name';
    const { result } = renderHook(() => useUpdateKnowledge(), {
      wrapper: createWrapper(),
    });

    await result.current.saveKnowledgeConfiguration({
      kb_id: 'kb-1',
      name: 'Renamed Dataset',
    });

    expect(mockUpdateKb).toHaveBeenCalledTimes(1);
    const [, body] = mockUpdateKb.mock.calls[0];
    expect(body.name).toBe('Renamed Dataset');
  });
});
