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

import { FilterFormField, FormFieldType } from '@/components/dynamic-form';
import { TFunction } from 'i18next';

export const confluenceConstant = (t: TFunction) => [
  {
    label: t('setting.dataSourceFieldConfluenceUsername'),
    name: 'config.credentials.confluence_username',
    type: FormFieldType.Text,
    placeholder: 'Email or username',
    dependencies: ['config.is_cloud'],
    // Server/Data Center accepts a PAT alone, sent as a Bearer token.
    customValidate: (val: string, formValues: any) => {
      const isCloud = formValues?.config?.is_cloud !== false;
      if (isCloud && !val?.trim()) {
        return t('setting.dataSourceValidationFieldRequired', {
          label: t('setting.dataSourceFieldConfluenceUsername'),
        });
      }
      return true;
    },
  },
  {
    label: t('setting.dataSourceFieldConfluenceAccessToken'),
    name: 'config.credentials.confluence_access_token',
    type: FormFieldType.Password,
    required: true,
    placeholder: 'Confluence API token',
  },
  {
    label: t('setting.dataSourceFieldWikiBaseUrl'),
    name: 'config.wiki_base',
    type: FormFieldType.Text,
    required: false,
    placeholder: 'https://your-domain.atlassian.net/wiki',
    tooltip: t('setting.confluenceWikiBaseUrlTip'),
  },
  {
    label: t('setting.dataSourceFieldIsCloud'),
    name: 'config.is_cloud',
    type: FormFieldType.Switch,
    required: false,
    horizontal: true,
    valueClassName: 'items-end',
    tooltip: t('setting.confluenceIsCloudTip'),
  },
  {
    label: t('setting.dataSourceFieldIndexMode'),
    name: 'config.index_mode',
    type: FormFieldType.RadioGroup,
    options: [
      { label: t('setting.dataSourceOptionEverything'), value: 'everything' },
      { label: t('setting.dataSourceOptionSpace'), value: 'space' },
      { label: t('setting.dataSourceOptionPage'), value: 'page' },
    ],
  },
  {
    name: 'config.page_id',
    label: t('setting.dataSourceFieldPageId'),
    type: FormFieldType.Text,
    placeholder: '123456789',
    customValidate: (val: string, formValues: any) => {
      const index_mode = formValues?.config?.index_mode;
      if (!val && index_mode === 'page') {
        return t('setting.dataSourceValidationFieldRequired', {
          label: t('setting.dataSourceFieldPageId'),
        });
      }
      return true;
    },
    shouldRender: (formValues: any) => {
      const index_mode = formValues?.config?.index_mode;
      return index_mode === 'page';
    },
  },
  {
    name: 'config.space',
    label: t('setting.dataSourceFieldSpaceKey'),
    type: FormFieldType.Text,
    placeholder: 'ENG',
    customValidate: (val: string, formValues: any) => {
      const index_mode = formValues?.config?.index_mode;
      if (!val && index_mode === 'space') {
        return t('setting.dataSourceValidationFieldRequired', {
          label: t('setting.dataSourceFieldSpaceKey'),
        });
      }
      return true;
    },
    shouldRender: (formValues: any) => {
      const index_mode = formValues?.config?.index_mode;
      return index_mode === 'space';
    },
  },
  {
    name: 'config.index_recursively',
    label: t('setting.dataSourceFieldIndexRecursively'),
    type: FormFieldType.Switch,
    horizontal: true,
    valueClassName: 'items-end',
    shouldRender: (formValues: any) => {
      const index_mode = formValues?.config?.index_mode;
      return index_mode === 'page';
    },
  },
  {
    name: FilterFormField + '.tip',
    label: ' ',
    type: FormFieldType.Custom,
    shouldRender: (formValues: any) => {
      const index_mode = formValues?.config?.index_mode;
      return index_mode === 'everything';
    },
    render: () => (
      <div className="text-sm text-text-secondary bg-bg-card border border-border-button rounded-md px-3 py-2">
        {t('setting.dataSourceConfluenceEverythingTip')}
      </div>
    ),
  },
  {
    label: t('setting.dataSourceFieldSpaceKey'),
    name: 'config.space',
    type: FormFieldType.Text,
    required: false,
    hidden: true,
  },
  {
    label: t('setting.dataSourceFieldPageId'),
    name: 'config.page_id',
    type: FormFieldType.Text,
    required: false,
    hidden: true,
  },
  {
    label: t('setting.dataSourceFieldIndexRecursively'),
    name: 'config.index_recursively',
    type: FormFieldType.Checkbox,
    required: false,
    hidden: true,
  },
];
