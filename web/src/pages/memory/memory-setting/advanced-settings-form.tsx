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

import { FormFieldType, RenderField } from '@/components/dynamic-form';
import NumberInput from '@/components/originui/number-input';
import { SingleFormSlider } from '@/components/ui/dual-range-slider';
import { Label } from '@/components/ui/label';
import { RadioGroup, RadioGroupItem } from '@/components/ui/radio-group';
import { cn } from '@/lib/utils';
import { showPermissionField } from '@/ee/constants/feature-flags';
import { t } from 'i18next';
import { ListChevronsDownUp, ListChevronsUpDown } from 'lucide-react';
import { useState } from 'react';
import { z } from 'zod';

export const advancedSettingsFormSchema = {
  ...(showPermissionField ? { permissions: z.string().optional() } : {}),
  storage_type: z.enum(['table', 'graph']).optional(),
  forgetting_policy: z.enum(['LRU', 'FIFO']).optional(),
  temperature: z.number().optional(),
  system_prompt: z.string().optional(),
  user_prompt: z.string().optional(),
};
export const defaultAdvancedSettingsForm = {
  ...(showPermissionField ? { permissions: '' } : {}),
  storage_type: '',
  forgetting_policy: '',
  temperature: 0,
  system_prompt: '',
  user_prompt: '',
};
export const AdvancedSettingsForm = ({
  readOnly = false,
}: {
  readOnly?: boolean;
}) => {
  const [showAdvancedSettings, setShowAdvancedSettings] = useState(false);
  return (
    <>
      <div
        className={cn('flex items-center gap-1 w-full cursor-pointer', {
          'text-primary': showAdvancedSettings,
        })}
        onClick={() => setShowAdvancedSettings(!showAdvancedSettings)}
      >
        {showAdvancedSettings ? (
          <ListChevronsDownUp size={14} />
        ) : (
          <ListChevronsUpDown size={14} />
        )}
        {t('memory.config.advancedSettings')}
      </div>
      {showAdvancedSettings && (
        <>
          {showPermissionField && (
            <RenderField
              field={{
                name: 'permissions',
                label: t('memory.config.permission'),
                required: false,
                horizontal: true,
                // hideLabel: true,
                type: FormFieldType.Custom,
                render: (field) => (
                  <RadioGroup
                    defaultValue="me"
                    className="flex"
                    {...field}
                    disabled={readOnly}
                    onValueChange={(value) => {
                      field.onChange(value);
                    }}
                  >
                    <div className="flex items-center gap-3">
                      <RadioGroupItem value="me" id="r1" disabled={readOnly} />
                      <Label htmlFor="r1">{t('memory.config.onlyMe')}</Label>
                    </div>
                    <div className="flex items-center gap-3">
                      <RadioGroupItem
                        value="team"
                        id="r2"
                        disabled={readOnly}
                      />
                      <Label htmlFor="r2">{t('memory.config.team')}</Label>
                    </div>
                  </RadioGroup>
                ),
              }}
            />
          )}
          <RenderField
            field={{
              name: 'storage_type',
              label: t('memory.config.storageType'),
              type: FormFieldType.Select,
              horizontal: true,
              placeholder: t('memory.config.storageTypePlaceholder'),
              options: [
                { label: 'Table', value: 'table' },
                // { label: 'Graph', value: 'graph' },
              ],
              required: false,
              disabled: readOnly,
            }}
          />
          <RenderField
            field={{
              name: 'forgetting_policy',
              label: t('memory.config.forgetPolicy'),
              type: FormFieldType.Select,
              horizontal: true,
              // placeholder: t('memory.config.storageTypePlaceholder'),
              options: [
                // { label: 'LRU', value: 'LRU' },
                { label: 'FIFO', value: 'FIFO' },
              ],
              required: false,
              disabled: readOnly,
            }}
          />
          <RenderField
            field={{
              name: 'temperature',
              label: t('memory.config.temperature'),
              type: FormFieldType.Custom,
              horizontal: true,
              required: false,
              render: (field) => (
                <div className="flex gap-2 items-center">
                  <SingleFormSlider
                    {...field}
                    onChange={(value: number) => {
                      field.onChange(value);
                    }}
                    max={1}
                    step={0.01}
                    min={0}
                    disabled={readOnly}
                  ></SingleFormSlider>
                  <NumberInput
                    className={cn('h-6 w-16')}
                    max={1}
                    step={0.01}
                    min={0}
                    precision={2}
                    {...field}
                    hideIcons
                    disabled={readOnly}
                  ></NumberInput>
                </div>
              ),
            }}
          />
          <RenderField
            field={{
              className: '!items-start',
              name: 'system_prompt',
              label: t('memory.config.systemPrompt'),
              type: FormFieldType.Textarea,
              horizontal: true,
              placeholder: t('memory.config.systemPromptPlaceholder'),
              required: false,
              disabled: readOnly,
              fieldConfig: {
                resize: 'vertical',
                autoSize: {
                  minRows: 8,
                  maxRows: 16,
                },
              },
            }}
          />
          <RenderField
            field={{
              className: '!items-start',
              name: 'user_prompt',
              label: t('memory.config.userPrompt'),
              type: FormFieldType.Textarea,
              horizontal: true,
              placeholder: t('memory.config.userPromptPlaceholder'),
              required: false,
              disabled: readOnly,
              fieldConfig: {
                resize: 'vertical',
                autoSize: {
                  minRows: 6,
                  maxRows: 12,
                },
              },
            }}
          />
        </>
      )}
    </>
  );
};
