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

import { CanvasIssue, CanvasIssueType, IssueTarget } from './types';

export function collectSearchFilterIssues(
  params: Record<string, any> | undefined,
  target: IssueTarget,
): CanvasIssue[] {
  const incomplete = [
    'include_domains',
    'exclude_domains',
    'site_include',
    'site_exclude',
    'country_include',
    'language_include',
  ].some(
    (field) =>
      Array.isArray(params?.[field]) &&
      params[field].some(
        (value: unknown) => typeof value !== 'string' || !value.trim(),
      ),
  );
  return incomplete
    ? [
        {
          ...target,
          type: CanvasIssueType.MissingRequired,
          messageKey: 'flow.nodeFormInvalid',
          blocksRun: true,
        },
      ]
    : [];
}
