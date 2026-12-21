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

type IntegrationItem = { id?: string; name?: string };

export function useVisibleRoleIntegrationItems<T extends IntegrationItem>(
  _feature: 'model_provider' | 'data_source' | 'chat_channel',
  items: T[],
  getItemIDs: (item: T) => string[] = (item) => [item.id ?? item.name ?? ''],
): T[] {
  void getItemIDs;
  return items;
}
