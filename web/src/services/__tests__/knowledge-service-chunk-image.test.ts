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

import kbService from '@/services/knowledge-service';
import request from '@/utils/request';

const {
  get: mockGet,
  patch: mockPatch,
  post: mockPost,
} = request as unknown as {
  get: jest.Mock;
  patch: jest.Mock;
  post: jest.Mock;
};

jest.mock('@/utils/request', () => ({
  __esModule: true,
  default: Object.assign(jest.fn(), {
    get: jest.fn(),
    patch: jest.fn(),
    post: jest.fn(),
  }),
}));

jest.mock('@/utils/next-request', () => ({
  __esModule: true,
  default: jest.fn(),
}));

jest.mock('@/utils/api', () => ({
  __esModule: true,
  default: {
    chunkDetail: (datasetId: string, documentId: string, chunkId: string) =>
      `/datasets/${datasetId}/documents/${documentId}/chunks/${chunkId}`,
    chunkList: (datasetId: string, documentId: string) =>
      `/datasets/${datasetId}/documents/${documentId}/chunks`,
  },
}));

const DocumentIds = { kb_id: 'kb-1', doc_id: 'doc-1' };
const ChunkIds = { ...DocumentIds, chunk_id: 'chunk-1' };
const ListUrl = '/datasets/kb-1/documents/doc-1/chunks';
const DetailUrl = `${ListUrl}/chunk-1`;

beforeEach(() => {
  jest.clearAllMocks();
  mockPatch.mockResolvedValue({ data: { code: 0 } });
  mockPost.mockResolvedValue({ data: { code: 0 } });
});

describe('kbService.setChunk image update mode', () => {
  it('defaults to replace when a new image is uploaded', async () => {
    await kbService.setChunk({
      ...ChunkIds,
      image_base64: 'aGVsbG8=',
    });

    expect(mockPatch).toHaveBeenCalledWith(
      DetailUrl,
      expect.objectContaining({
        data: expect.objectContaining({ image_update_mode: 'replace' }),
      }),
    );
  });

  it('keeps an explicitly requested image update mode', async () => {
    await kbService.setChunk({
      ...ChunkIds,
      image_base64: 'aGVsbG8=',
      image_update_mode: 'append',
    });

    expect(mockPatch).toHaveBeenCalledWith(
      DetailUrl,
      expect.objectContaining({
        data: expect.objectContaining({ image_update_mode: 'append' }),
      }),
    );
  });

  it('does not ask for an image update when no image is uploaded', async () => {
    await kbService.setChunk({
      ...ChunkIds,
      content: 'updated content',
    });

    const [, config] = mockPatch.mock.calls[0];
    expect(config.data.image_update_mode).toBeUndefined();
  });
});

it('sends edited text after loading a content-only chunk', async () => {
  mockGet.mockResolvedValueOnce({
    data: { code: 0, data: { id: 'chunk-1', content: 'Stored text' } },
  });
  const response = await kbService.getChunk(ChunkIds);
  expect(mockGet).toHaveBeenCalledWith(DetailUrl);
  expect(response.data.data.content_with_weight).toBe('Stored text');

  await kbService.setChunk({
    ...response.data.data,
    ...ChunkIds,
    content_with_weight: 'Edited text',
  });
  expect(mockPatch.mock.calls[0][1].data.content).toBe('Edited text');
});

describe.each([
  { method: 'setChunk', ids: ChunkIds, transport: mockPatch, url: DetailUrl },
  {
    method: 'createChunk',
    ids: DocumentIds,
    transport: mockPost,
    url: ListUrl,
  },
] as const)('$method request mapping', ({ method, ids, transport, url }) => {
  async function sentBody(fields: Record<string, unknown>) {
    await kbService[method]({ ...ids, ...fields });
    expect(transport).toHaveBeenCalledTimes(1);
    const [endpoint, config] = transport.mock.calls[0];
    expect(endpoint).toBe(url);
    return JSON.parse(JSON.stringify(config.data));
  }

  it('prefers editor arrays over empty strings from a mixed payload', async () => {
    const body = await sentBody({
      content: 'Updated chunk content',
      important_keywords: '',
      important_kwd: [],
      questions: '',
      question_kwd: [],
      tag_kwd: [],
      tag_feas: {},
      available: false,
    });
    expect(body).toEqual({
      content: 'Updated chunk content',
      important_keywords: [],
      questions: [],
      tag_kwd: [],
      tag_feas: {},
      available: false,
    });
  });

  it('prefers edited text, lists and availability over stale REST fields', async () => {
    const body = await sentBody({
      content: 'Stored text',
      content_with_weight: 'Edited text',
      important_keywords: ['old'],
      important_kwd: ['new'],
      questions: ['Old?'],
      question_kwd: ['New?'],
      available: false,
      available_int: 1,
    });
    expect(body).toEqual({
      content: 'Edited text',
      important_keywords: ['new'],
      questions: ['New?'],
      available: true,
    });
  });

  it('preserves explicit empty edits and zero availability', async () => {
    const body = await sentBody({
      content: 'Stored text',
      content_with_weight: '',
      important_keywords: ['old'],
      important_kwd: [],
      questions: ['Old?'],
      question_kwd: [],
      available: true,
      available_int: 0,
    });
    expect(body).toEqual({
      content: '',
      important_keywords: [],
      questions: [],
      available: false,
    });
  });

  it('preserves REST-only values', async () => {
    const fields = {
      content: 'REST content',
      important_keywords: ['keyword'],
      questions: ['Question?'],
      available: false,
      tag_kwd: ['tag'],
      tag_feas: { tag: 3 },
      positions: [[1, 2, 3, 4, 5]],
    };
    expect(await sentBody(fields)).toEqual(fields);
  });

  it('maps editor-only fields', async () => {
    const body = await sentBody({
      content_with_weight: 'New content',
      important_kwd: [],
      question_kwd: [],
      available_int: 1,
    });
    expect(body).toEqual({
      content: 'New content',
      important_keywords: [],
      questions: [],
      available: true,
    });
  });

  it('omits unspecified fields from JSON', async () => {
    expect(await sentBody({ content_with_weight: 'Only text' })).toEqual({
      content: 'Only text',
    });
  });
});
