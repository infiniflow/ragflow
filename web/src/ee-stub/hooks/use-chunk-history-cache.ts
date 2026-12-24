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

export interface ChunkHistoryCache {
  invalidateAfterEdit: () => void;
  invalidateAfterSwitch: () => void;
}

const noop = () => {};

/**
 * Enterprise seam for the chunk caches the shared requests keep in step. Open
 * source keeps no chunk history, so there is no version panel or chunk detail
 * to refresh and every callback does nothing.
 */
export function useChunkHistoryCache(): ChunkHistoryCache {
  return { invalidateAfterEdit: noop, invalidateAfterSwitch: noop };
}
