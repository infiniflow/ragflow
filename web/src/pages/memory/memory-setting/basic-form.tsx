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

import { AvatarUpload } from '@/components/avatar-upload';
import { RAGFlowFormItem } from '@/components/ragflow-form';
import { Input } from '@/components/ui/input';
import { MultiSelect } from '@/components/ui/multi-select';
import { DESCRIPTION_MAX_LENGTH } from '@/constants/common';
import { MemoryType, memoryPipelineOptions } from '@/pages/memories/constants';
import { t } from 'i18next';
import { z } from 'zod';
export const basicInfoSchema = {
  name: z.string().min(1, { message: t('common.namePlaceholder') }),
  avatar: z.string().optional(),
  description: z
    .string()
    .max(DESCRIPTION_MAX_LENGTH, {
      message: t('common.descriptionMaxLength', {
        max: DESCRIPTION_MAX_LENGTH,
      }),
    })
    .optional(),
  // Which built-in extraction pipeline runs. Kept in the basic block rather
  // than the collapsed advanced block: it is the memory's main behavior, not a
  // tuning knob. raw is always stored server-side and is not selectable.
  memory_type: z.array(z.string()).optional(),
};
export const defaultBasicInfo = {
  name: '',
  avatar: '',
  description: '',
  memory_type: [MemoryType.Facts],
};
export const BasicInfo = ({ readOnly = false }: { readOnly?: boolean }) => {
  return (
    <>
      <RAGFlowFormItem
        name={'name'}
        label={t('memories.name')}
        required={true}
        horizontal={true}
        // tooltip={field.tooltip}
        // labelClassName={labelClassName || field.labelClassName}
      >
        {(field) => {
          return <Input {...field} disabled={readOnly}></Input>;
        }}
      </RAGFlowFormItem>
      <RAGFlowFormItem
        name={'avatar'}
        label={t('memory.config.avatar')}
        required={false}
        horizontal={true}
        // tooltip={field.tooltip}
        // labelClassName={labelClassName || field.labelClassName}
      >
        {(field) => {
          return (
            <div className={readOnly ? 'pointer-events-none opacity-60' : ''}>
              <AvatarUpload {...field}></AvatarUpload>
            </div>
          );
        }}
      </RAGFlowFormItem>
      <RAGFlowFormItem
        name={'memory_type'}
        label={t('memories.memoryPipeline')}
        required={false}
        horizontal={true}
        tooltip={t('memories.memoryPipelineTip')}
      >
        {(field) => {
          return (
            <div className={readOnly ? 'pointer-events-none opacity-60' : ''}>
              <MultiSelect
                options={memoryPipelineOptions(t)}
                value={field.value ?? []}
                onValueChange={field.onChange}
                disabled={readOnly}
              />
            </div>
          );
        }}
      </RAGFlowFormItem>
      <RAGFlowFormItem
        name={'description'}
        label={t('memory.config.description')}
        required={false}
        horizontal={true}
        className="!items-start"
        // tooltip={field.tooltip}
        // labelClassName={labelClassName || field.labelClassName}
      >
        {(field) => {
          return (
            <Input
              {...field}
              disabled={readOnly}
              maxLength={DESCRIPTION_MAX_LENGTH}
              placeholder={t('memory.config.descriptionPlaceholder')}
            ></Input>
          );
        }}
      </RAGFlowFormItem>
    </>
  );
};
