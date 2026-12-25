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

import { cn } from '@/lib/utils';
import { TriangleAlert } from 'lucide-react';
import { useTranslation } from 'react-i18next';

// Shared "unavailable" label for a saved parser binding whose pipeline or
// pinned version was deleted: ParserTreeSelect renders it for a missing
// select value, the dataset file row for a document that can no longer parse.
// The text color comes from the caller (TreeSelect's trigger paints a missing
// value with text-text-secondary on its own).
export function ParserUnavailableLabel({ className }: { className?: string }) {
  const { t } = useTranslation();
  return (
    <span className={cn('flex items-center gap-1.5', className)}>
      <TriangleAlert className="size-4 flex-shrink-0" />
      <span className="truncate">
        {t('knowledgeConfiguration.parserOptionUnavailable')}
      </span>
    </span>
  );
}
