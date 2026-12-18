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

import nextRequest from '@/utils/next-request';
import { applyDatasetParserConfig } from './knowledge-service';

jest.mock('@/utils/next-request', () => ({
  __esModule: true,
  default: jest.fn(),
}));
jest.mock('@/utils/request', () => ({
  __esModule: true,
  default: {},
}));
jest.mock('@/utils/api', () => ({
  __esModule: true,
  default: {},
}));

it('applies saved dataset parser settings with a bodyless POST', async () => {
  await applyDatasetParserConfig('dataset-1');

  expect(nextRequest).toHaveBeenCalledWith({
    url: '/api/v1/datasets/dataset-1/documents/apply-parser-config',
    method: 'post',
    datasetId: 'dataset-1',
    skipGlobalErrorNotification: true,
  });
  expect(jest.mocked(nextRequest).mock.calls[0][0]).not.toHaveProperty('data');
});
