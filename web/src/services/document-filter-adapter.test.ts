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

import {
  adaptDocumentFilter,
  adaptDocumentRunStatusFilter,
} from './document-filter-adapter';

describe('document status filter adapter', () => {
  it('groups task statuses into the visible document status options', () => {
    expect(
      adaptDocumentFilter({
        suffix: { pdf: 8 },
        metadata: {},
        ingestion_status: {
          UNSTART: 1,
          CREATED: 2,
          SCHEDULED: 1,
          RUNNING: 3,
          STOPPING: 1,
          STOPPED: 1,
          COMPLETED: 4,
          FAILED: 1,
        },
      }).run_status,
    ).toEqual({
      '0': 1,
      QUEUED: 3,
      '1': 4,
      '2': 1,
      '3': 4,
      '4': 1,
    });

    expect(adaptDocumentRunStatusFilter(['QUEUED', '1', '3'])).toEqual([
      'CREATED',
      'SCHEDULED',
      'RUNNING',
      'STOPPING',
      'COMPLETED',
    ]);
  });

  it('only shows status options present in the dataset', () => {
    expect(
      adaptDocumentFilter({
        suffix: { pdf: 2 },
        metadata: { empty_metadata: { true: 1 } },
        ingestion_status: { RUNNING: 1, COMPLETED: 1 },
      }).run_status,
    ).toEqual({
      '1': 1,
      '3': 1,
    });
  });

  it('expands each selected option into its task statuses', () => {
    expect(adaptDocumentRunStatusFilter(['1', '3'])).toEqual([
      'RUNNING',
      'STOPPING',
      'COMPLETED',
    ]);
  });
});
