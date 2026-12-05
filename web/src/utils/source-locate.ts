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
  AudioExtensions,
  ExceptiveType,
  VideoExtensions,
} from '@/constants/common';
import { supportsAdditionalSourceLocate } from '@/ee/utils/source-locate-private';

const SourceLocateExtensions = new Set([
  ...ExceptiveType.filter((ext) => ext !== 'html' && ext !== 'htm'),
  'json',
  ...AudioExtensions,
  ...VideoExtensions,
]);

/** True when the citation should open the in-app preview locate drawer. */
export const supportsSourceLocate = (ext?: string) =>
  supportsAdditionalSourceLocate(ext) ||
  SourceLocateExtensions.has(ext?.toLowerCase() ?? '');
