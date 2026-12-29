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
import { useTranslation } from 'react-i18next';

type GraphEntityCountProps = {
  totalEntities: number;
  returnedEntities: number;
  className?: string;
};

export function GraphEntityCount({
  totalEntities,
  returnedEntities,
  className,
}: GraphEntityCountProps) {
  const { t } = useTranslation();

  return (
    <div
      className={cn(
        'rounded-md border border-border-button bg-bg-card px-2 py-1 text-xs text-text-secondary',
        className,
      )}
      data-testid="graph-entity-count"
    >
      {t('knowledgeCompilation.graphEntityCount', {
        returned: returnedEntities,
        total: totalEntities,
      })}
    </div>
  );
}
