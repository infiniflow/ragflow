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

import { BeginQueryType } from '../../constant';
import { BeginQuery } from '../../interface';

const EmptyValue = '—';

type UploadedFile = { name?: string };

function formatFileNames(value: unknown): string {
  const files = (Array.isArray(value) ? value : [value]) as UploadedFile[];
  return files
    .map((file) => file?.name)
    .filter((name): name is string => Boolean(name))
    .join(', ');
}

/** Renders a submitted Begin input as a one-line summary. */
export function formatBeginParameterValue(param: BeginQuery): string {
  const { type, value } = param;
  if (value === undefined || value === null || value === '') {
    return EmptyValue;
  }
  if (type === BeginQueryType.File) {
    return formatFileNames(value) || EmptyValue;
  }
  if (typeof value === 'object') {
    return JSON.stringify(value);
  }
  return String(value);
}
