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

import { FormFieldConfig, FormFieldType } from '@/components/dynamic-form';
import { TFunction } from 'i18next';
import { TypesWithArray } from '../constant';
import { buildConversationVariableSelectOptions } from '../utils';
export { TypesWithArray } from '../constant';
// const TypesWithoutArray = Object.values(JsonSchemaDataType).filter(
//   (item) => item !== JsonSchemaDataType.Array,
// );
// const TypesWithArray = [
//   ...TypesWithoutArray,
//   ...TypesWithoutArray.map((item) => `array<${item}>`),
// ];

export const GlobalFormFields = (t: TFunction<'translation', undefined>) =>
  [
    {
      label: t('flow.name'),
      name: 'name',
      placeholder: t('common.namePlaceholder'),
      required: true,
      validation: {
        pattern: /^[a-zA-Z_0-9]+$/,
        message: t('flow.variableNameMessage'),
      },
      type: FormFieldType.Text,
    },
    {
      label: t('flow.type'),
      name: 'type',
      placeholder: '',
      required: true,
      type: FormFieldType.Select,
      options: buildConversationVariableSelectOptions(),
    },
    {
      label: t('flow.defaultValue'),
      name: 'value',
      placeholder: '',
      type: FormFieldType.Textarea,
      fieldConfig: { className: 'overflow-auto', resize: 'vertical' },
    },
    {
      label: t('flow.description'),
      name: 'description',
      placeholder: t('flow.variableDescription'),
      type: FormFieldType.Textarea,
      fieldConfig: { className: 'overflow-auto', resize: 'vertical' },
    },
  ] as FormFieldConfig[];

export const GlobalVariableFormDefaultValues = {
  name: '',
  type: TypesWithArray.String,
  value: '',
  description: '',
};

export const TypeMaps = {
  [TypesWithArray.String]: FormFieldType.Textarea,
  [TypesWithArray.Number]: FormFieldType.Number,
  [TypesWithArray.Boolean]: FormFieldType.Checkbox,
  [TypesWithArray.Object]: FormFieldType.Textarea,
  [TypesWithArray.ArrayString]: FormFieldType.Textarea,
  [TypesWithArray.ArrayNumber]: FormFieldType.Textarea,
  [TypesWithArray.ArrayBoolean]: FormFieldType.Textarea,
  [TypesWithArray.ArrayObject]: FormFieldType.Textarea,
};
