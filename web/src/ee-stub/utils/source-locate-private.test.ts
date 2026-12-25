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

import type { IHighlight } from 'react-pdf-highlighter';
import { getSourceLocatePageNumber } from './source-locate-private';

const HighlightAtThirdPage: IHighlight = {
  id: 'highlight-3',
  comment: { text: '', emoji: '' },
  content: { text: 'PDF chunk' },
  position: {
    pageNumber: 3,
    boundingRect: {
      x1: 10,
      x2: 20,
      y1: 15,
      y2: 25,
      width: 72,
      height: 72,
    },
    rects: [],
  },
};

describe('getSourceLocatePageNumber OSS fallback', () => {
  it('always keeps the existing first-page behavior', () => {
    expect(getSourceLocatePageNumber()).toBe(1);
    expect(getSourceLocatePageNumber([])).toBe(1);
    expect(getSourceLocatePageNumber([HighlightAtThirdPage])).toBe(1);
  });
});
