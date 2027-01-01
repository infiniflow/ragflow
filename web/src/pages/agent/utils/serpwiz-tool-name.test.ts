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

import { isSerpWizOperator, isSerpWizToolRecord } from './serpwiz-tool-name';

describe('isSerpWizOperator', () => {
  it.each([
    'SerpWizSearch',
    'serpwizsearch',
    'serpwiz',
    ' serpwiz_search ',
    'SERPWIZ',
  ])('accepts the SerpWiz alias %p', (name) => {
    expect(isSerpWizOperator(name)).toBe(true);
  });

  it.each(['serpwiz_maps', 'google', '', undefined, 5])(
    'rejects %p',
    (name) => {
      expect(isSerpWizOperator(name)).toBe(false);
    },
  );
});

describe('isSerpWizToolRecord', () => {
  it.each([
    [{ component_name: 'SerpWizSearch' }, true],
    [{ component_name: ' serpwiz ' }, true],
    [{ component_name: 'CustomSearch', function_name: 'serpwiz' }, true],
    [
      {
        component_name: 'Bing',
        params: { function_name: 'serpwiz_search' },
      },
      true,
    ],
    [{ component_name: 'Agent', function_name: 'serpwiz' }, false],
    [{ tool_name: 'Agent', function_name: 'serpwiz' }, true],
    [{ name: 'Agent', function_name: 'serpwiz' }, true],
    [{ component_name: 'Retrieval', function_name: 'serpwiz' }, false],
    [{ component_name: 'SearchApiSearch', function_name: 'serpwiz' }, false],
    [{ component_name: 'Bing', function_name: 'web_lookup' }, false],
  ])('%j -> %s', (tool, expected) => {
    expect(isSerpWizToolRecord(tool)).toBe(expected);
  });
});
