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

import { getPreviewBusinessError } from './use-preview-file';

jest.mock('./hooks', () => ({
  useFetchDocument: () => ({ fetchDocument: jest.fn() }),
}));

function buffer(content: string): ArrayBuffer {
  return new TextEncoder().encode(content).buffer as ArrayBuffer;
}

describe('getPreviewBusinessError', () => {
  it('extracts a backend business error returned with HTTP 200', () => {
    expect(
      getPreviewBusinessError(
        buffer('  {"code":102,"message":"document not found"}'),
      ),
    ).toBe('document not found');
  });

  it('does not treat successful JSON or binary content as an error', () => {
    expect(
      getPreviewBusinessError(buffer('{"code":0,"data":"body"}')),
    ).toBeNull();
    expect(getPreviewBusinessError(buffer('II*\u0000binary'))).toBeNull();
  });
});
