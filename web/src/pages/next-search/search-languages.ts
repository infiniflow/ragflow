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

// Match the Search App reader before MultiSelect receives its initial value.
export function normalizeSearchLanguages(stored: unknown): string[] {
  const values = Array.isArray(stored) ? stored : [stored];
  return values
    .filter((value): value is string => typeof value === 'string')
    .map((value) => value.trim())
    .filter(Boolean);
}

// The server merges keys. Omit an untouched selection so an unrelated save
// cannot restore languages cleared in another tab. An explicit [] still clears.
export function searchLanguageUpdate(stored: unknown, selected: unknown) {
  const before = normalizeSearchLanguages(stored);
  const after = normalizeSearchLanguages(selected);
  if (
    before.length === after.length &&
    before.every((value, i) => value === after[i])
  ) {
    return {};
  }
  return { cross_languages: after };
}
