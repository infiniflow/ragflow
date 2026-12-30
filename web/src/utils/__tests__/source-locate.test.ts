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

import { supportsSourceLocate } from '../source-locate';

describe('supportsSourceLocate', () => {
  it('accepts every previewable document extension, case-insensitively', () => {
    expect(supportsSourceLocate('pdf')).toBe(true);
    expect(supportsSourceLocate('docx')).toBe(true);
    expect(supportsSourceLocate('XLSX')).toBe(true);
    expect(supportsSourceLocate('xls')).toBe(true);
    // Support follows the previewable set rather than a hand-picked list: a
    // document the preview can render is also one the citation can locate in.
    expect(supportsSourceLocate('DOCX')).toBe(true);
  });

  it('rejects extensions outside the previewable set and missing ones', () => {
    // HTML is previewable but not locatable: it renders as one whole document,
    // so there is no offset a citation could point at.
    expect(supportsSourceLocate('HTML')).toBe(false);
    expect(supportsSourceLocate('exe')).toBe(false);
    expect(supportsSourceLocate('bin')).toBe(false);
    expect(supportsSourceLocate(undefined)).toBe(false);
  });
});
