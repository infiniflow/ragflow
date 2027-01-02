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
  isContextDevOperator,
  isContextDevToolRecord,
} from './contextdev-tool-name';

it('matches only the Context.dev extraction aliases', () => {
  const aliases = [
    'ContextDevExtract',
    'contextdevextract',
    ' CONTEXTDEV_EXTRACT ',
  ];
  expect(
    [...aliases, 'contextdev', 'scrapedo_extract', null].filter(
      isContextDevOperator,
    ),
  ).toEqual(aliases);
});

it('falls back to the function name only for unknown component names', () => {
  const tool = { function_name: 'contextdev_extract' };
  expect(isContextDevToolRecord({ ...tool, component_name: 'Custom' })).toBe(
    true,
  );
  expect(isContextDevToolRecord({ ...tool, component_name: 'Agent' })).toBe(
    false,
  );
});
