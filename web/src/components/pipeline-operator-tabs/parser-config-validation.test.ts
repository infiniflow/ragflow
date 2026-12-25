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

import i18n from '@/locales/config';
import { z } from 'zod';
import { parseParserConfig } from './parser-config-validation';

// The operator form schemas reach @/routes via navigate-hooks, which builds a
// browser router at import time and crashes outside a browser.
jest.mock('@/components/compilation-template-form-field', () => ({}));
jest.mock('@/routes', () => ({ Routes: {} }));

type CollectedIssue = {
  path: (string | number)[];
  message?: string;
  code?: string;
};

function collectIssues(parserConfig: Record<string, any> | undefined) {
  const issues: CollectedIssue[] = [];
  const ctx = {
    addIssue: (issue: CollectedIssue) => {
      issues.push(issue);
    },
  };
  parseParserConfig(parserConfig, ctx as never, i18n.t);
  return issues;
}

describe('parseParserConfig: extractor toggles', () => {
  it('re-paths an enabled keywords group with top_n 0 onto parser_config', () => {
    const issues = collectIssues({
      'Extractor:abc': { keywords: { enabled: true, top_n: 0 } },
    });
    expect(issues).toEqual([
      {
        path: ['parser_config', 'Extractor:abc', 'keywords', 'top_n'],
        message: i18n.t('flow.extractorKeywordsTopNMissing'),
        code: z.ZodIssueCode.custom,
      },
    ]);
  });

  it('flags a tags group without a tag file', () => {
    const issues = collectIssues({
      'Extractor:abc': { tags: { enabled: true, top_n: 3 } },
    });
    expect(issues.map((x) => x.path.join('.'))).toEqual([
      'parser_config.Extractor:abc.tags.tag_file_id',
    ]);
  });

  it('accepts the untouched defaults (every group switched off)', () => {
    expect(collectIssues({ 'Extractor:abc': {} })).toEqual([]);
  });
});

describe('parseParserConfig: TableChunker', () => {
  it('accepts untouched defaults and integers in [1, 100]', () => {
    expect(collectIssues({ 'TableChunker:tbl': {} })).toEqual([]);
    expect(
      collectIssues({ 'TableChunker:tbl': { rows_per_chunk: 5 } }),
    ).toEqual([]);
    expect(
      collectIssues({ 'TableChunker:tbl': { rows_per_chunk: 100 } }),
    ).toEqual([]);
  });

  it('rejects out-of-range or fractional rows_per_chunk', () => {
    const expectedMessage = i18n.t('flow.tableRowsPerChunkRangeMessage', {
      min: 1,
      max: 100,
    });
    const zeroIssues = collectIssues({
      'TableChunker:tbl': { rows_per_chunk: 0 },
    });
    expect(zeroIssues).toEqual([
      {
        path: ['parser_config', 'TableChunker:tbl', 'rows_per_chunk'],
        message: expectedMessage,
        code: z.ZodIssueCode.custom,
      },
    ]);

    const overMaxIssues = collectIssues({
      'TableChunker:tbl': { rows_per_chunk: 101 },
    });
    expect(overMaxIssues.map((x) => x.path.join('.'))).toEqual([
      'parser_config.TableChunker:tbl.rows_per_chunk',
    ]);

    const fractionalIssues = collectIssues({
      'TableChunker:tbl': { rows_per_chunk: 1.5 },
    });
    expect(fractionalIssues.map((x) => x.path.join('.'))).toEqual([
      'parser_config.TableChunker:tbl.rows_per_chunk',
    ]);
  });
});
