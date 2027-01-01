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

import { isGainflowOperator, isGainflowToolRecord } from './gainflow-tool-name';

describe('isGainflowOperator', () => {
  it.each([
    'GainflowSearch',
    'gainflowsearch',
    'gainflow',
    ' gainflow_search ',
    'GAINFLOW',
  ])('accepts the Gainflow alias %p', (name) => {
    expect(isGainflowOperator(name)).toBe(true);
  });

  it.each(['gainflow_contents', 'exa', '', undefined, 5])(
    'rejects %p',
    (name) => {
      expect(isGainflowOperator(name)).toBe(false);
    },
  );
});

describe('isGainflowToolRecord', () => {
  it.each([
    [{ component_name: 'GainflowSearch' }, true],
    [{ component_name: ' gainflow ' }, true],
    [{ component_name: 'CustomSearch', function_name: 'gainflow' }, true],
    [
      {
        component_name: 'Bing',
        params: { function_name: 'gainflow_search' },
      },
      true,
    ],
    [{ component_name: 'Agent', function_name: 'gainflow' }, false],
    [{ component_name: ' agent ', function_name: 'gainflow' }, false],
    [{ tool_name: 'Agent', function_name: 'gainflow' }, true],
    [{ name: 'Agent', function_name: 'gainflow' }, true],
    [{ component_name: 'Retrieval', function_name: 'gainflow' }, false],
    [{ component_name: 'OctenSearch', function_name: 'gainflow' }, false],
    [{ component_name: 'Bing', function_name: 'web_lookup' }, false],
  ])('%j -> %s', (tool, expected) => {
    expect(isGainflowToolRecord(tool)).toBe(expected);
  });
});
