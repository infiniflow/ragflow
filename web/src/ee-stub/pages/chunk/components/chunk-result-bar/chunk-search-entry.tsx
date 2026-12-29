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

import { SearchInput } from '@/components/ui/input';
import { cn } from '@/lib/utils';

export interface ChunkSearchEntryProps {
  className?: string;
  searchString?: string;
  handleInputChange?: (e: React.ChangeEvent<HTMLInputElement>) => void;
}

/**
 * Enterprise seam for the chunk list's search box. Open source searches the
 * chunk text only, so this slot keeps the plain box it has always had: no mode
 * switch, and the search placeholder that comes with the input.
 */
export function ChunkSearchEntry({
  className,
  searchString,
  handleInputChange,
}: ChunkSearchEntryProps) {
  return (
    <SearchInput
      className={cn('w-28', className)}
      onChange={handleInputChange}
      value={searchString}
    />
  );
}
