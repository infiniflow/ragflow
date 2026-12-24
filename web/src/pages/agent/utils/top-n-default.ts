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

/**
 * Return `values` unchanged when a non-null `top_n` is already set,
 * otherwise return a copy with `top_n` set to `defaultTopN`.
 * Shared by the search-tool forms that expose a Top N field.
 */
export function withTopNDefault<T extends { top_n?: unknown }>(
  values: T,
  defaultTopN: number,
): T {
  return values?.top_n !== undefined && values?.top_n !== null
    ? values
    : { ...values, top_n: defaultTopN };
}
