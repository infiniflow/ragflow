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

import { isDatasetId } from '../dataset-util';

describe('isDatasetId', () => {
  test('accepts 32-char hex ids from both backends', () => {
    expect(isDatasetId('1b33f6e2922f11f182a6eb24e39177ff')).toBe(true);
    expect(isDatasetId('1B33F6E2922F11F182A6EB24E39177FF')).toBe(true);
  });

  test('rejects variable references mixed into dataset_ids', () => {
    expect(isDatasetId('sys.query')).toBe(false);
    expect(isDatasetId('env.vvvv')).toBe(false);
    expect(isDatasetId('begin@file')).toBe(false);
    expect(isDatasetId('Retrieval:abc@content')).toBe(false);
  });

  test('rejects other non-id values', () => {
    expect(isDatasetId('')).toBe(false);
    expect(isDatasetId('timeline002')).toBe(false);
    expect(isDatasetId('1b33f6e2-922f-11f1-82a6-eb24e39177ff')).toBe(false);
    expect(isDatasetId('1b33f6e2922f11f182a6eb24e39177f')).toBe(false);
  });
});
