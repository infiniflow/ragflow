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

// The option list is short (≤10 fixed types) and needs custom per-row
// count + check styling; the plain Select matches the design, unlike
// SelectWithSearch.
// eslint-disable-next-line no-restricted-imports
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
} from '@/components/ui/select';
import type { IAvailableProvider } from '@/interfaces/database/llm';
import { mapModelKey } from '@/pages/user-setting/setting-model/instance-card/available-models';
import { useTranslation } from 'react-i18next';

/** Sentinel value for the "All models" option (no filtering). */
export const MODEL_TYPE_ALL = 'all';

/** Display order of provider model types in the filter dropdown. */
const MODEL_TYPE_ORDER = [
  'chat',
  'embedding',
  'rerank',
  'vision',
  'asr',
  'tts',
  'ocr',
  'decision',
  'scoring',
];

const typeLabel = (type: string) =>
  mapModelKey[type as keyof typeof mapModelKey] || type;

/**
 * Shared SelectItem styles: hide the built-in check icon (selection is
 * indicated by the highlight only, per design) and apply a highlight
 * (background + primary text + medium weight) to the checked option.
 */
const MODEL_TYPE_ITEM_CLASS =
  'pe-2 [&_.lucide-check]:hidden [&>span:last-child]:w-full data-[state=checked]:bg-border-button data-[state=checked]:text-text-primary data-[state=checked]:font-medium';

export function buildModelTypeOptions(providers: IAvailableProvider[]) {
  const counts: Record<string, number> = {};
  providers.forEach((provider) =>
    new Set(provider.model_types ?? []).forEach((type) => {
      if (type !== 'doc_parse') {
        counts[type] = (counts[type] ?? 0) + 1;
      }
    }),
  );
  const known = MODEL_TYPE_ORDER.filter((type) => counts[type] > 0);
  const extra = Object.keys(counts)
    .filter((type) => !MODEL_TYPE_ORDER.includes(type))
    .sort();
  return [...known, ...extra].map((type) => ({
    value: type,
    label: typeLabel(type),
    count: counts[type],
  }));
}

/**
 * Single-select model-type filter shown next to the "Available models"
 * section header (Lanhu "model group B" design). Options list each type
 * with the number of providers supporting it; selecting a type filters the
 * provider list to providers whose `model_types` include it.
 */
export function ModelTypeFilter({
  providers,
  value,
  onChange,
}: {
  providers: IAvailableProvider[];
  value: string;
  onChange: (value: string) => void;
}) {
  const { t } = useTranslation();
  const options = buildModelTypeOptions(providers);
  // The trigger shows only the type label; counts live in the option list.
  const selectedLabel =
    value === MODEL_TYPE_ALL
      ? t('setting.allModels')
      : (options.find((option) => option.value === value)?.label ?? value);

  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger
        className="h-7 w-[110px] shrink-0 border-border-button text-xs"
        data-testid="model-type-filter"
        aria-label={t('setting.modelTypeFilter')}
      >
        <div className="truncate whitespace-nowrap">{selectedLabel}</div>
      </SelectTrigger>
      <SelectContent className="w-[180px]">
        <SelectItem value={MODEL_TYPE_ALL} className={MODEL_TYPE_ITEM_CLASS}>
          <span className="flex w-full items-center justify-between gap-4">
            <span className="truncate">{t('setting.allModels')}</span>
            <span className="tabular-nums opacity-60">{providers.length}</span>
          </span>
        </SelectItem>
        {options.map((option) => (
          <SelectItem
            key={option.value}
            value={option.value}
            className={MODEL_TYPE_ITEM_CLASS}
          >
            <span className="flex w-full items-center justify-between gap-4">
              <span className="truncate">{option.label}</span>
              <span className="tabular-nums opacity-60">{option.count}</span>
            </span>
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
