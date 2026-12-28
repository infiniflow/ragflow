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
 * The chat's decision model inherits the tenant default when the chat row has
 * no override. The settings form shows that effective default so the field is
 * not blank after creating a chat, while the submit path maps an untouched
 * default back to null to keep the chat following later default changes.
 */
export function resolveDecisionModelFormValue(
  persistedId: string | null | undefined,
  defaultId: string,
): string | null {
  return persistedId || defaultId || null;
}

export function resolveDecisionModelSubmitValue(
  value: string | null | undefined,
  defaultId: string,
  persistedId: string | null | undefined,
): string | null {
  if (!value) {
    return null;
  }
  if (!persistedId && value === defaultId) {
    return null;
  }
  return value;
}
