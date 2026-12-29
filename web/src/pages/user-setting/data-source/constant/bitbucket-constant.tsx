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

export const bitbucketConstant = (t: TFunction) => [
  {
    label: t('setting.dataSourceFieldBitbucketAccountEmail'),
    name: 'config.credentials.bitbucket_account_email',
    type: FormFieldType.Email,
    required: true,
    placeholder: 'you@example.com',
  },
  {
    label: t('setting.dataSourceFieldBitbucketApiToken'),
    name: 'config.credentials.bitbucket_api_token',
    type: FormFieldType.Password,
    required: true,
    placeholder: 'Atlassian API token',
  },
  {
    label: t('setting.dataSourceFieldWorkspace'),
    name: 'config.workspace',
    type: FormFieldType.Text,
    required: true,
    placeholder: 'atlassian',
    tooltip: t('setting.bitbucketTopWorkspaceTip'),
  },
  {
    label: t('setting.dataSourceFieldIndexMode'),
    name: 'config.index_mode',
    type: FormFieldType.RadioGroup,
    options: [
      {
        label: t('setting.dataSourceOptionRepositories'),
        value: 'repositories',
      },
      { label: t('setting.dataSourceOptionProjects'), value: 'projects' },
      { label: t('setting.dataSourceOptionWorkspace'), value: 'workspace' },
    ],
  },
  {
    label: t('setting.dataSourceFieldRepositorySlugs'),
    name: 'config.repository_slugs',
    type: FormFieldType.Text,
    placeholder: 'repo-one, repo-two',
    customValidate: (val: string, formValues: any) => {
      const index_mode = formValues?.config?.index_mode;
      if (!val && index_mode === 'repositories') {
        return t('setting.dataSourceValidationFieldRequired', {
          label: t('setting.dataSourceFieldRepositorySlugs'),
        });
      }
      return true;
    },
    shouldRender: (formValues: any) => {
      const index_mode = formValues?.config?.index_mode;
      return index_mode === 'repositories';
    },
    tooltip: t('setting.bitbucketRepositorySlugsTip'),
  },
  {
    label: t('setting.dataSourceFieldProjects'),
    name: 'config.projects',
    type: FormFieldType.Text,
    placeholder: 'PROJ1, PROJ2',
    customValidate: (val: string, formValues: any) => {
      const index_mode = formValues?.config?.index_mode;
      if (!val && index_mode === 'projects') {
        return t('setting.dataSourceValidationFieldRequired', {
          label: t('setting.dataSourceFieldProjects'),
        });
      }
      return true;
    },
    shouldRender: (formValues: any) => {
      const index_mode = formValues?.config?.index_mode;
      return index_mode === 'projects';
    },
    tooltip: t('setting.bitbucketProjectsTip'),
  },
  {
    name: FilterFormField + '.tip',
    label: ' ',
    type: FormFieldType.Custom,
    shouldRender: (formValues: any) => {
      const index_mode = formValues?.config?.index_mode;
      return index_mode === 'workspace';
    },
    render: () => (
      <div className="text-sm text-text-secondary bg-bg-card border border-border-button rounded-md px-3 py-2">
        {t('setting.bitbucketWorkspaceTip')}
      </div>
    ),
  },
];
