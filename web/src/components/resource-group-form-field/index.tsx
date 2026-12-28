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

import { SelectWithSearch } from '@/components/originui/select-with-search';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { useFormField } from '@/components/ui/form';
import { useResourceGroups } from '@/hooks/use-resource-groups';
import {
  ComponentPropsWithoutRef,
  ComponentRef,
  forwardRef,
  useMemo,
} from 'react';
import { useFormContext, useWatch } from 'react-hook-form';
import { useTranslation } from 'react-i18next';

const ResourceGroupSelect = forwardRef<
  ComponentRef<typeof SelectWithSearch>,
  ComponentPropsWithoutRef<typeof SelectWithSearch>
>(function ResourceGroupSelect(props, ref) {
  const { formItemId } = useFormField();
  return <SelectWithSearch {...props} triggerId={formItemId} ref={ref} />;
});

export function ResourceGroupFormField({
  disabled = false,
  horizontal = true,
}: {
  disabled?: boolean;
  horizontal?: boolean;
}) {
  const { t } = useTranslation();
  const { groups, loading } = useResourceGroups();
  const { control } = useFormContext();
  const current = String(useWatch({ control, name: 'resource_group' }) ?? '');

  const options = useMemo(() => {
    const next = [
      {
        label: t('knowledgeConfiguration.resourceGroupDefault'),
        value: '',
      },
      ...groups.map((group) => ({
        label: group.has_elasticsearch
          ? t('knowledgeConfiguration.resourceGroupOptionSearch', {
              name: group.name,
              engine: group.storage_engine,
            })
          : t('knowledgeConfiguration.resourceGroupOption', {
              name: group.name,
              engine: group.storage_engine,
            }),
        value: group.name,
      })),
    ];
    if (current && !groups.some((group) => group.name === current)) {
      next.push({ label: current, value: current });
    }
    return next;
  }, [current, groups, t]);

  if (!loading && groups.length === 0 && !current) {
    return null;
  }

  return (
    <RAGFlowFormItem
      name="resource_group"
      label={t('knowledgeConfiguration.resourceGroup')}
      tooltip={
        disabled
          ? t('knowledgeConfiguration.resourceGroupLockedTip')
          : t('knowledgeConfiguration.resourceGroupTip')
      }
      horizontal={horizontal}
    >
      <ResourceGroupSelect
        options={options}
        triggerClassName="w-full"
        disabled={disabled || loading}
        testId="ds-settings-basic-resource-group-select"
      />
    </RAGFlowFormItem>
  );
}
