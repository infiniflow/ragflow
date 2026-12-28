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

import { ModelTreeSelect, ModelTypeMap } from '@/components/model-tree-select';
import {
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form';
import { useTranslate } from '@/hooks/common-hooks';
import { useFetchDatasetPipelineConfiguration } from '@/hooks/use-knowledge-request';
import { cn } from '@/lib/utils';
import { FieldValues, useFormContext } from 'react-hook-form';
import { EmbeddingSelect } from './embedding-select';

interface IProps {
  line?: 1 | 2;
  isEdit?: boolean;
  label?: string;
  name?: string;
}

export function EmbeddingModelItem({
  line = 1,
  isEdit,
  resourceTenantId,
}: IProps & { resourceTenantId?: string }) {
  const { t } = useTranslate('knowledgeConfiguration');
  const form = useFormContext();
  const { data: knowledgeDetails } = useFetchDatasetPipelineConfiguration({
    isEdit,
  });
  const disabled = knowledgeDetails.chunk_count > 0;
  return (
    <FormField
      control={form.control}
      name={'embedding_model'}
      render={({ field }) => (
        <FormItem className={cn('items-center space-y-0')}>
          <div
            className={cn('flex', {
              'items-center': line === 1,
              'flex-col gap-1': line === 2,
            })}
          >
            <FormLabel
              required
              tooltip={t('embeddingModelTip')}
              className={cn('text-sm whitespace-wrap', {
                'w-1/4': line === 1,
              })}
            >
              {t('embeddingModel')}
            </FormLabel>
            <div className={cn('text-text-primary', { 'w-3/4': line === 1 })}>
              <FormControl>
                <EmbeddingSelect
                  isEdit={!!isEdit}
                  field={field}
                  disabled={disabled}
                  testId="ds-settings-basic-embedding-model-select"
                  resourceTenantId={resourceTenantId}
                ></EmbeddingSelect>
              </FormControl>
            </div>
          </div>
          <div className="flex pt-1">
            <div className={line === 1 ? 'w-1/4' : ''}></div>
            <FormMessage />
          </div>
        </FormItem>
      )}
    />
  );
}

export const LLMSelect = ({
  isEdit,
  field,
  disabled = false,
  resourceTenantId,
}: {
  isEdit: boolean;
  field: FieldValues;
  name?: string;
  disabled?: boolean;
  resourceTenantId?: string;
}) => {
  const { t } = useTranslate('knowledgeConfiguration');
  return (
    <ModelTreeSelect
      modelTypes={ModelTypeMap.llm_id}
      onChange={(value) => {
        field.onChange(value);
      }}
      disabled={disabled && !isEdit}
      value={field.value}
      placeholder={t('embeddingModelPlaceholder')}
      resourceTenantId={resourceTenantId}
    />
  );
};
