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

import { buildDocumentIngestPayload } from './document-ingest-adapter';

describe('buildDocumentIngestPayload', () => {
  it('forces delete for a parse request', () => {
    expect(
      buildDocumentIngestPayload({
        documentIds: ['doc-1'],
        run: 1,
        option: { delete: false, apply_kb: true },
      }),
    ).toEqual({
      doc_ids: ['doc-1'],
      run: 1,
      delete: true,
      apply_kb: true,
    });
  });

  it('adds delete when a parse request has no options', () => {
    expect(
      buildDocumentIngestPayload({ documentIds: ['doc-1'], run: 1 }),
    ).toEqual({ doc_ids: ['doc-1'], run: 1, delete: true });
  });

  it('does not add delete to a cancel request', () => {
    expect(
      buildDocumentIngestPayload({ documentIds: ['doc-1'], run: 2 }),
    ).toEqual({ doc_ids: ['doc-1'], run: 2 });
  });
});
