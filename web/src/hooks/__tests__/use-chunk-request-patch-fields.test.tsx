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
import { useCreateChunk } from '../use-chunk-request';

const mockSetChunk = jest.fn();

jest.mock('@/services/knowledge-service', () => ({
  __esModule: true,
  default: {
    setChunk: (...args: unknown[]) => mockSetChunk(...args),
    createChunk: jest.fn(),
    getChunk: jest.fn(),
  },
}));

jest.mock('@/components/ui/message', () => ({
  __esModule: true,
  default: {
    success: jest.fn(),
    info: jest.fn(),
    error: jest.fn(),
    warning: jest.fn(),
  },
}));

jest.mock('@/components/image', () => ({ evictDocumentImage: jest.fn() }));
jest.mock('@/ee/hooks/use-chunk-history-cache', () => ({
  useChunkHistoryCache: () => ({
    invalidateAfterEdit: jest.fn(),
    invalidateAfterSwitch: jest.fn(),
  }),
}));
jest.mock('@/ee/hooks/use-chunk-id-query', () => ({
  useChunkIdQuery: () => undefined,
}));
jest.mock('@/hooks/route-hook', () => ({
  useGetKnowledgeSearchParams: () => ({
    type: '',
    documentId: 'doc-1',
    knowledgeId: 'kb-1',
  }),
}));
jest.mock('@/routes', () => ({ Routes: {} }));
jest.mock('react-i18next', () => ({
  __esModule: true,
  useTranslation: () => ({ t: (key: string) => key }),
  initReactI18next: { type: '3rdParty', init: jest.fn() },
}));

const baseline = {
  id: 'chunk-1',
  chunk_id: 'chunk-1',
  content_with_weight: 'same text',
  important_kwd: ['alpha'],
  question_kwd: ['beta'],
  available_int: 1,
  tag_kwd: ['tag-a'],
  tag_feas: { 'tag-a': 3 },
  img_id: '',
};

describe('useCreateChunk sends only changed derived fields', () => {
  let queryClient: any;
  let wrapper: ({ children }: { children?: any }) => JSX.Element;
  beforeEach(() => {
    jest.clearAllMocks();
    mockSetChunk.mockResolvedValue({
      data: { code: 0, data: { status: 'processing' } },
    });
    queryClient = new QueryClient({
      defaultOptions: { mutations: { retry: false } },
    });
    wrapper = ({ children }: { children?: any }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
  });

  it('text-only edit omits unchanged important_keywords/questions/tag_feas from the PATCH body', async () => {
    const { result } = renderHook(() => useCreateChunk(), { wrapper });
    await act(async () => {
      await result.current.createChunk({
        chunk_id: 'chunk-1',
        doc_id: 'doc-1',
        kb_id: 'kb-1',
        content_with_weight: 'NEW TEXT', // only this changed
        important_kwd: ['alpha'],
        question_kwd: ['beta'],
        tag_kwd: ['tag-a'],
        tag_feas: { 'tag-a': 3 },
        originalChunk: baseline,
      });
    });
    expect(mockSetChunk).toHaveBeenCalledTimes(1);
    const body = mockSetChunk.mock.calls[0][0];
    expect(body.content_with_weight).toBe('NEW TEXT');
    expect(body).not.toHaveProperty('important_kwd');
    expect(body).not.toHaveProperty('question_kwd');
    expect(body).not.toHaveProperty('tag_feas');
    expect(body).not.toHaveProperty('tag_kwd');
  });

  it('combined edit includes only the explicitly changed fields plus explicit clears', async () => {
    const { result } = renderHook(() => useCreateChunk(), { wrapper });
    await act(async () => {
      await result.current.createChunk({
        chunk_id: 'chunk-1',
        doc_id: 'doc-1',
        kb_id: 'kb-1',
        content_with_weight: 'same text',
        important_kwd: [], // explicit clear
        question_kwd: ['beta'],
        tag_kwd: ['tag-a'],
        tag_feas: { 'tag-a': 3 },
        originalChunk: baseline,
      });
    });
    const body = mockSetChunk.mock.calls[0][0];
    expect(body.important_kwd).toEqual([]); // clear sent
    expect(body).not.toHaveProperty('question_kwd'); // unchanged, omitted
    expect(body).not.toHaveProperty('tag_feas');
  });
});

// P1-A: a GET chunk with no stored tags has NO tag_feas key (mapChunkToLegacy
// does not default it). The modal turns that into {} on submit. A text-only
// edit must NOT send tag_feas: {} as if the user cleared tags, otherwise the
// backend treats it as an edit and never applies tags re-derived from the new
// body.
const baselineWithoutTags = {
  id: 'chunk-2',
  chunk_id: 'chunk-2',
  content_with_weight: 'same text',
  important_kwd: ['alpha'],
  question_kwd: [],
  available_int: 1,
  tag_kwd: [],
  img_id: '',
  // no tag_feas key — exactly what GET returns for an untagged chunk
};

describe('useCreateChunk handles an absent tag_feas baseline', () => {
  let queryClient: any;
  let wrapper: ({ children }: { children?: any }) => JSX.Element;
  beforeEach(() => {
    jest.clearAllMocks();
    mockSetChunk.mockResolvedValue({
      data: { code: 0, data: { status: 'processing' } },
    });
    queryClient = new QueryClient({
      defaultOptions: { mutations: { retry: false } },
    });
    wrapper = ({ children }: { children?: any }) => (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
  });

  it('treats an untagged chunk with all fields unchanged as a no-op', async () => {
    const { result } = renderHook(() => useCreateChunk(), { wrapper });
    let outcome: any;
    await act(async () => {
      outcome = await result.current.createChunk({
        chunk_id: 'chunk-2',
        doc_id: 'doc-1',
        kb_id: 'kb-1',
        content_with_weight: 'same text', // unchanged
        important_kwd: ['alpha'], // unchanged
        question_kwd: [], // unchanged
        available_int: 1, // unchanged — modal always submits this
        tag_kwd: [], // unchanged
        tag_feas: {}, // modal default, baseline absent
        originalChunk: baselineWithoutTags,
      });
    });
    expect(outcome.action).toBe('noop');
    expect(mockSetChunk).not.toHaveBeenCalled();
  });

  it('text-only edit of an untagged chunk omits tag_feas from the PATCH body', async () => {
    const { result } = renderHook(() => useCreateChunk(), { wrapper });
    await act(async () => {
      await result.current.createChunk({
        chunk_id: 'chunk-2',
        doc_id: 'doc-1',
        kb_id: 'kb-1',
        content_with_weight: 'NEW BODY WITH TAGS TO DERIVE',
        important_kwd: ['alpha'],
        question_kwd: [],
        tag_kwd: [],
        tag_feas: {}, // modal default from transformTagFeaturesArrayToArray(undefined)
        originalChunk: baselineWithoutTags,
      });
    });
    expect(mockSetChunk).toHaveBeenCalledTimes(1);
    const body = mockSetChunk.mock.calls[0][0];
    expect(body.content_with_weight).toBe('NEW BODY WITH TAGS TO DERIVE');
    expect(body).not.toHaveProperty('tag_feas');
  });
});
