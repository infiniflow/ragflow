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

import { isScrapeDoOperator, isScrapeDoToolRecord } from './scrapedo-tool-name';

it('matches every spelling of the Scrape.do tool name and no other name', () => {
  const spellings = [
    'ScrapeDoExtract',
    'scrapedoextract',
    ' scrapedo_extract ',
    'SCRAPEDO_EXTRACT',
  ];
  const others = ['scrapedo', 'tavily_extract', '', undefined, 5];

  expect([...spellings, ...others].filter(isScrapeDoOperator)).toEqual(
    spellings,
  );
});

describe('isScrapeDoToolRecord', () => {
  it.each([
    [{ component_name: 'ScrapeDoExtract' }, true],
    [{ component_name: ' scrapedo_extract ' }, true],
    [{ component_name: 'Custom', function_name: 'scrapedo_extract' }, true],
    [{ component_name: 'Agent', function_name: 'scrapedo_extract' }, false],
    [{ tool_name: 'Agent', function_name: 'scrapedo_extract' }, true],
    [{ name: 'Agent', function_name: 'scrapedo_extract' }, true],
    [{ component_name: 'Retrieval', function_name: 'scrapedo_extract' }, false],
    [{ component_name: 'Custom', function_name: 'web_lookup' }, false],
  ])('%j -> %s', (tool, expected) => {
    expect(isScrapeDoToolRecord(tool)).toBe(expected);
  });
});
