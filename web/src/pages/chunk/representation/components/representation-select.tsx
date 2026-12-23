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

import {
  SelectWithSearch,
  type SelectWithSearchFlagOptionType,
} from '@/components/originui/select-with-search';
import { type IStructureGraphTemplate } from '@/interfaces/database/document-structure';
import { cn } from '@/lib/utils';
import { formatKindLabel } from '@/utils/compilation-template-util';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';

interface RepresentationSelectProps {
  templates: IStructureGraphTemplate[];
  value?: string;
  onChange?: (value: string) => void;
  onTriggerClick?: () => boolean | void;
  triggerClassName?: string;
}

export function RepresentationSelect({
  templates,
  value,
  onChange,
  onTriggerClick,
  triggerClassName,
}: RepresentationSelectProps) {
  const { t } = useTranslation();
  const options = useMemo<SelectWithSearchFlagOptionType[]>(() => {
    return templates.map((template) => ({
      value: template.template_id,
      label: (
        <span className="flex items-center gap-2">
          <span className="truncate">{template.template_name}</span>
          <span className="text-xs text-text-secondary shrink-0">
            {formatKindLabel(t, template.kind)}
          </span>
        </span>
      ),
      keywords: [template.template_name, template.kind],
    }));
  }, [templates, t]);

  return (
    <SelectWithSearch
      options={options}
      value={value}
      onChange={onChange}
      onTriggerClick={onTriggerClick}
      // Compact header rows need w-fit: SelectWithSearch has no shrink-wrap
      // layer, so the trigger sizes to its label. Cap the width — template
      // names are server-returned text and truncate beyond the cap.
      triggerClassName={cn('w-fit max-w-60', triggerClassName)}
    />
  );
}
