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

import { useEffect } from 'react';
import { useBuiltinItems } from './builtin-pipeline-list';

// Reports the filtered built-in pipeline catalog state (matched item count and
// loading flag) up to the agents list so it can decide the empty-state without
// re-deriving the filtering logic. Mounted only for the Pipeline tab, so the
// catalog request stays gated on that view (React Query dedupes it with the
// section's own call).
export function BuiltinCatalogProbe({
  canvasCategory,
  searchString,
  onReport,
}: {
  canvasCategory: string;
  searchString?: string;
  onReport: (state: { length: number; loading: boolean }) => void;
}) {
  const { items, loading } = useBuiltinItems(canvasCategory, searchString);

  useEffect(() => {
    onReport({ length: items.length, loading });
  }, [items.length, loading, onReport]);

  return null;
}
