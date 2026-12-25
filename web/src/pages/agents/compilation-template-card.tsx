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

import { HomeCard } from '@/components/home-card';
import { MoreButton } from '@/components/more-button';
import { Badge } from '@/components/ui/badge';
import { ICompilationTemplateGroup } from '@/interfaces/database/compilation-template';
import { formatKindLabel } from '@/utils/compilation-template-util';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';

import { CompilationTemplateDropdown } from './compilation-template-dropdown';

type CompilationTemplateCardProps = {
  data: ICompilationTemplateGroup;
  onClick?: () => void;
  onDelete: (id: string) => void;
};

export function CompilationTemplateCard({
  data,
  onClick,
  onDelete,
}: CompilationTemplateCardProps) {
  const { t } = useTranslation();
  const kinds = useMemo(
    () => Array.from(new Set((data.templates ?? []).map((item) => item.kind))),
    [data.templates],
  );

  return (
    <HomeCard
      data={data}
      showReleaseTime
      onClick={onClick}
      moreDropdown={
        <CompilationTemplateDropdown data={data} onDelete={onDelete}>
          <MoreButton />
        </CompilationTemplateDropdown>
      }
      extra={
        kinds.length > 0 ? (
          <div className="flex flex-wrap gap-2 mt-2">
            {kinds.map((kind) => (
              <Badge key={kind} variant="secondary">
                {formatKindLabel(t, kind)}
              </Badge>
            ))}
          </div>
        ) : null
      }
    />
  );
}
