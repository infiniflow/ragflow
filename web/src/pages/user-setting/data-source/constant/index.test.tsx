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

import type { TFunction } from 'i18next';
import { FormFieldType } from '@/components/dynamic-form';
import {
  DataSourceFormDefaultValues,
  DataSourceKey,
  generateDataSourceInfo,
  getDataSourceFieldsWithExtras,
  getCommonExtraDefaultValues,
  mergeDataSourceFormValues,
  normalizeSharePointRoots,
} from './index';

const translate = ((key: string) => key) as TFunction;

describe('Data source form merging', () => {
  it('merges values without interpreting connector-specific fields', () => {
    const values = {
      source: DataSourceKey.SHAREPOINT,
      config: { root_folder_id: 'saved-root' },
    };
    expect(mergeDataSourceFormValues({}, values)).toEqual(values);
  });
});

describe('SharePoint file selection', () => {
  it('edits multiple roots as tags and loads a saved single root', () => {
    const fields = getDataSourceFieldsWithExtras(
      translate,
      DataSourceKey.SHAREPOINT,
    );
    expect(
      fields.find((field) => field.name === 'config.root_folder_ids'),
    ).toMatchObject({ type: FormFieldType.Tag });
    const values = mergeDataSourceFormValues(
      DataSourceFormDefaultValues[DataSourceKey.SHAREPOINT],
      normalizeSharePointRoots({
        source: DataSourceKey.SHAREPOINT,
        config: { root_folder_id: ' old-root ' },
      }),
    );
    expect(values.config.root_folder_ids).toEqual(['old-root']);
    expect(values.config).not.toHaveProperty('root_folder_id');
    const edited = mergeDataSourceFormValues(values, {
      config: { root_folder_ids: ['a', 'b', 'c'] },
    });
    expect(edited.config.root_folder_ids).toEqual(['a', 'b', 'c']);
  });

  it('keeps an explicitly cleared root list empty', () => {
    const values = mergeDataSourceFormValues(
      DataSourceFormDefaultValues[DataSourceKey.SHAREPOINT],
      normalizeSharePointRoots({
        source: DataSourceKey.SHAREPOINT,
        config: { root_folder_id: 'old-root', root_folder_ids: [] },
      }),
    );
    expect(values.config.root_folder_ids).toEqual([]);
    expect(values.config).not.toHaveProperty('root_folder_id');
  });

  it('offers optional scope and exclusion settings without enabling deletion', () => {
    const fields = getDataSourceFieldsWithExtras(
      translate,
      DataSourceKey.SHAREPOINT,
    );
    for (const name of [
      'drive_id',
      'root_folder_ids',
      'excluded_extensions',
      'excluded_folder_names',
      'excluded_folder_paths',
      'exclude_videos',
    ]) {
      expect(
        fields.find((field) => field.name === `config.${name}`),
      ).toMatchObject({ required: false });
    }
    const values = mergeDataSourceFormValues(
      DataSourceFormDefaultValues[DataSourceKey.SHAREPOINT],
      getCommonExtraDefaultValues(),
      {
        config: {
          excluded_extensions: ['.MP4'],
          excluded_folder_paths: ['Projects/Archive'],
          exclude_videos: false,
        },
      },
    );
    expect(values.config).toMatchObject({
      excluded_extensions: ['.MP4'],
      excluded_folder_paths: ['Projects/Archive'],
      exclude_videos: false,
      sync_deleted_files: false,
    });
  });

  it('does not show folder exclusions on sources that have not implemented them', () => {
    const fields = getDataSourceFieldsWithExtras(
      translate,
      DataSourceKey.GOOGLE_DRIVE,
    );
    expect(
      fields.some((field) => field.name === 'config.excluded_folder_paths'),
    ).toBe(false);
  });
});

describe('Xquik data source', () => {
  it('registers its catalog entry and defaults', () => {
    const info = generateDataSourceInfo(translate)[DataSourceKey.XQUIK];
    const defaults = DataSourceFormDefaultValues[DataSourceKey.XQUIK];

    expect(info.name).toBe('Xquik');
    expect(info.description).toBe('setting.xquikDescription');
    expect(defaults).toEqual({
      name: '',
      source: 'xquik',
      config: {
        query: '',
        query_type: 'Latest',
        page_size: 100,
        max_pages: 10,
        batch_size: 32,
        request_delay: 0.5,
        credentials: { xquik_api_key: '' },
      },
    });
  });

  it('keeps the API key secret and bounds page usage', () => {
    const fields = getDataSourceFieldsWithExtras(
      translate,
      DataSourceKey.XQUIK,
    ) as Array<{
      name: string;
      type?: FormFieldType;
      required?: boolean;
      validation?: { min?: number; max?: number };
    }>;
    const apiKey = fields.find(
      (field) => field.name === 'config.credentials.xquik_api_key',
    );
    const pageSize = fields.find((field) => field.name === 'config.page_size');
    const maxPages = fields.find((field) => field.name === 'config.max_pages');

    expect(apiKey?.type).toBe(FormFieldType.Password);
    expect(apiKey?.required).toBe(true);
    expect(pageSize?.validation).toMatchObject({ min: 1, max: 10000 });
    expect(maxPages?.validation).toMatchObject({ min: 1, max: 1000 });
  });
});

describe('Mayday data source', () => {
  it('registers its catalog entry and defaults', () => {
    const info = generateDataSourceInfo(translate)[DataSourceKey.MAYDAY];
    const defaults = DataSourceFormDefaultValues[DataSourceKey.MAYDAY];

    expect(info.name).toBe('Mayday');
    expect(info.description).toBe('setting.maydayDescription');
    expect(defaults).toEqual({
      name: '',
      source: 'mayday',
      config: {
        base_url: '',
        token_url: '',
        collections: '',
        languages: '',
        credentials: { client_id: '', client_secret: '' },
      },
    });
  });

  it('requires only the credentials and keeps the secret hidden', () => {
    const fields = getDataSourceFieldsWithExtras(
      translate,
      DataSourceKey.MAYDAY,
    ) as Array<{ name: string; type?: FormFieldType; required?: boolean }>;
    const required = fields
      .filter((field) => field.required)
      .map((field) => field.name);
    const secret = fields.find(
      (field) => field.name === 'config.credentials.client_secret',
    );

    expect(required).toEqual([
      'config.credentials.client_id',
      'config.credentials.client_secret',
    ]);
    expect(secret?.type).toBe(FormFieldType.Password);
    expect(fields.map((field) => field.name)).toEqual(
      expect.arrayContaining(['config.collections', 'config.languages']),
    );
  });
});

describe('Taskade data source', () => {
  it('registers its catalog entry and defaults', () => {
    const info = generateDataSourceInfo(translate)[DataSourceKey.TASKADE];
    const defaults = DataSourceFormDefaultValues[DataSourceKey.TASKADE];

    expect(info.name).toBe('Taskade');
    expect(info.description).toBe('setting.taskadeDescription');
    expect(defaults).toEqual({
      name: '',
      source: 'taskade',
      config: {
        workspace_ids: '',
        include_notes: true,
        credentials: { taskade_api_token: '' },
      },
    });
  });

  it('requires only the token and keeps it hidden', () => {
    const fields = getDataSourceFieldsWithExtras(
      translate,
      DataSourceKey.TASKADE,
    ) as Array<{ name: string; type?: FormFieldType; required?: boolean }>;
    const required = fields
      .filter((field) => field.required)
      .map((field) => field.name);
    const token = fields.find(
      (field) => field.name === 'config.credentials.taskade_api_token',
    );

    expect(required).toEqual(['config.credentials.taskade_api_token']);
    expect(token?.type).toBe(FormFieldType.Password);
    expect(fields.map((field) => field.name)).toEqual(
      expect.arrayContaining(['config.workspace_ids', 'config.include_notes']),
    );
  });
});

describe('Sitemap data source', () => {
  it('registers its catalog entry and defaults', () => {
    const info = generateDataSourceInfo(translate)[DataSourceKey.SITEMAP];
    const defaults = DataSourceFormDefaultValues[DataSourceKey.SITEMAP];

    expect(info.name).toBe('Sitemap');
    expect(info.description).toBe('setting.sitemapDescription');
    expect(defaults).toEqual({
      name: '',
      source: 'sitemap',
      config: {
        sitemap_url: '',
        url_filter: '',
        url_exclude_filter: '',
        follow_pdf_links: false,
        restrict_pdf_to_domain: true,
        user_agent: '',
        batch_size: 10,
      },
    });
  });

  it('requires the sitemap URL and only shows the domain restriction when following PDFs', () => {
    const fields = getDataSourceFieldsWithExtras(
      translate,
      DataSourceKey.SITEMAP,
    ) as Array<{
      name: string;
      type?: FormFieldType;
      required?: boolean;
      validation?: { min?: number };
      shouldRender?: (values: any) => boolean;
    }>;
    const sitemapUrl = fields.find((f) => f.name === 'config.sitemap_url');
    const restrict = fields.find(
      (f) => f.name === 'config.restrict_pdf_to_domain',
    );
    const batchSize = fields.find((f) => f.name === 'config.batch_size');

    const exclude = fields.find((f) => f.name === 'config.url_exclude_filter');

    expect(sitemapUrl?.required).toBe(true);
    expect(exclude?.required).toBe(false);
    expect(exclude?.type).toBe(FormFieldType.Text);
    expect(restrict?.type).toBe(FormFieldType.Switch);
    expect(
      restrict?.shouldRender?.({ config: { follow_pdf_links: false } }),
    ).toBe(false);
    expect(
      restrict?.shouldRender?.({ config: { follow_pdf_links: true } }),
    ).toBe(true);
    expect(batchSize?.validation?.min).toBe(1);
  });
});

describe('Google Drive data source', () => {
  it('lets a folder-only connector leave My Drive emails empty', () => {
    const fields = getDataSourceFieldsWithExtras(
      translate,
      DataSourceKey.GOOGLE_DRIVE,
    ) as Array<{ name: string; required?: boolean }>;
    const myDriveEmails = fields.find(
      (field) => field.name === 'config.my_drive_emails',
    );
    const sharedFolderUrls = fields.find(
      (field) => field.name === 'config.shared_folder_urls',
    );

    expect(myDriveEmails?.required).toBe(false);
    expect(sharedFolderUrls?.required).toBe(true);
  });
});

describe('REST API data source', () => {
  const oauth = { config: { auth_type: 'oauth2_client_credentials' } };
  const bearer = { config: { auth_type: 'bearer' } };
  const fields = getDataSourceFieldsWithExtras(
    translate,
    DataSourceKey.REST_API,
  ) as Array<{
    name: string;
    type?: FormFieldType;
    options?: Array<{ value: string }>;
    shouldRender?: (values: any) => boolean;
    customValidate?: (val: string, values: any) => string | boolean;
  }>;
  const field = (name: string) => fields.find((f) => f.name === name);

  it('offers OAuth 2.0 client credentials as an auth type', () => {
    const authType = field('config.auth_type');
    expect(authType?.options?.map((o) => o.value)).toContain(
      'oauth2_client_credentials',
    );
    expect(
      DataSourceFormDefaultValues[DataSourceKey.REST_API].config.credentials,
    ).toMatchObject({ client_id: '', client_secret: '' });
  });

  it('starts with the OAuth defaults the form shows', () => {
    // The source defaults replace field-level defaultValue, and DynamicForm
    // skips customValidate while a value is undefined.
    expect(
      DataSourceFormDefaultValues[DataSourceKey.REST_API].config.auth_config,
    ).toMatchObject({ token_url: '', client_auth_method: 'body' });
  });

  it('shows the OAuth fields only for OAuth and requires the essentials', () => {
    const names = [
      'config.auth_config.token_url',
      'config.credentials.client_id',
      'config.credentials.client_secret',
      'config.auth_config.scope',
      'config.auth_config.client_auth_method',
      'config.auth_config.token_params',
    ];
    for (const name of names) {
      expect(field(name)?.shouldRender?.(oauth)).toBe(true);
      expect(field(name)?.shouldRender?.(bearer)).toBe(false);
    }
    expect(field('config.credentials.client_secret')?.type).toBe(
      FormFieldType.Password,
    );
    expect(
      field('config.auth_config.client_auth_method')?.options?.map(
        (o) => o.value,
      ),
    ).toEqual(['body', 'basic']);

    const required = {
      'config.auth_config.token_url':
        'setting.restApiValidationTokenUrlRequired',
      'config.credentials.client_id':
        'setting.restApiValidationClientIdRequired',
      'config.credentials.client_secret':
        'setting.restApiValidationClientSecretRequired',
    };
    for (const [name, message] of Object.entries(required)) {
      const validate = field(name)?.customValidate;
      expect(validate?.('', oauth)).toBe(message);
      expect(validate?.('value', oauth)).toBe(true);
      expect(validate?.('', bearer)).toBe(true);
    }
  });
});

describe.each([
  ['MySQL', DataSourceKey.MYSQL],
  ['PostgreSQL', DataSourceKey.POSTGRESQL],
])('%s data source', (_label, key) => {
  it('exposes a bounded batch size for large table syncs', () => {
    const fields = getDataSourceFieldsWithExtras(translate, key) as Array<{
      name: string;
      validation?: { min?: number };
    }>;
    const batchSize = fields.find((f) => f.name === 'config.batch_size');

    expect(batchSize?.validation?.min).toBe(1);
    expect(DataSourceFormDefaultValues[key].config).toMatchObject({
      batch_size: 32,
    });
  });
});

describe('Azure DevOps data source', () => {
  it('registers its catalog entry and defaults', () => {
    const info = generateDataSourceInfo(translate)[DataSourceKey.AZURE_DEVOPS];
    const defaults = DataSourceFormDefaultValues[DataSourceKey.AZURE_DEVOPS];

    expect(info.name).toBe('Azure DevOps');
    expect(info.description).toBe('setting.azure_devopsDescription');
    expect(defaults).toMatchObject({
      name: '',
      source: DataSourceKey.AZURE_DEVOPS,
      config: {
        base_url: '',
        organization: '',
        index_mode: 'organization',
        projects: '',
        repositories: '',
        content_types: 'both',
        credentials: { azure_devops_pat: '' },
      },
    });
  });

  it('validates organization requires collection path when empty', () => {
    const fields = getDataSourceFieldsWithExtras(
      translate,
      DataSourceKey.AZURE_DEVOPS,
    ) as Array<{
      name: string;
      customValidate?: (val: string, formValues?: any) => boolean | string;
    }>;
    const orgField = fields.find((f) => f.name === 'config.organization');
    expect(orgField).toBeDefined();
    const validate = orgField!.customValidate!;

    // Valid when organization is explicitly provided
    expect(validate('contoso', { config: { base_url: '' } })).toBe(true);
    expect(
      validate('contoso', { config: { base_url: 'https://dev.azure.com' } }),
    ).toBe(true);

    // Valid when base_url includes collection path
    expect(
      validate('', {
        config: {
          base_url: 'http://tfs.corp.local:8080/tfs/DefaultCollection',
        },
      }),
    ).toBe(true);
    expect(
      validate('', {
        config: { base_url: 'https://dev.azure.com/myorg' },
      }),
    ).toBe(true);

    // Invalid when both are empty
    expect(validate('', { config: { base_url: '' } })).toBe(
      'setting.dataSourceValidationFieldRequired',
    );

    // Invalid when base_url is root-only
    expect(
      validate('', { config: { base_url: 'https://dev.azure.com' } }),
    ).toBe('setting.dataSourceValidationFieldRequired');
    expect(
      validate('', { config: { base_url: 'https://dev.azure.com/' } }),
    ).toBe('setting.dataSourceValidationFieldRequired');
    expect(
      validate('', { config: { base_url: 'http://tfs.corp.local:8080' } }),
    ).toBe('setting.dataSourceValidationFieldRequired');
  });

  it('validates base_url rejects malformed URLs and URLs with query or fragment', () => {
    const fields = getDataSourceFieldsWithExtras(
      translate,
      DataSourceKey.AZURE_DEVOPS,
    ) as Array<{
      name: string;
      customValidate?: (val: string, formValues?: any) => boolean | string;
    }>;
    const baseUrlField = fields.find((f) => f.name === 'config.base_url');
    expect(baseUrlField).toBeDefined();
    const validate = baseUrlField!.customValidate!;

    expect(validate('')).toBe(true);
    expect(validate('https://dev.azure.com')).toBe(true);
    expect(validate('http://tfs.corp.local:8080/tfs')).toBe(true);

    // Invalid scheme
    expect(validate('ftp://dev.azure.com')).toBe(
      'setting.azureDevOpsBaseUrlTip',
    );

    // Triple-slash input parses to host=DefaultCollection per WHATWG URL
    // semantics, so it is accepted as a (single-label) host.
    expect(validate('https:///DefaultCollection')).toBe(true);

    // Query or fragment
    expect(validate('https://dev.azure.com/myorg?test=1')).toBe(
      'setting.azureDevOpsBaseUrlTip',
    );
    expect(validate('https://dev.azure.com/myorg#frag')).toBe(
      'setting.azureDevOpsBaseUrlTip',
    );

    // Credentials
    expect(validate('https://user:pass@dev.azure.com')).toBe(
      'setting.azureDevOpsPatTip',
    );
  });

  it('validates organization rejects query and fragment URLs', () => {
    const fields = getDataSourceFieldsWithExtras(
      translate,
      DataSourceKey.AZURE_DEVOPS,
    ) as Array<{
      name: string;
      customValidate?: (val: string, formValues?: any) => boolean | string;
    }>;
    const orgField = fields.find((f) => f.name === 'config.organization');
    expect(orgField).toBeDefined();
    const validate = orgField!.customValidate!;

    expect(validate('myorg?test=1', { config: { base_url: '' } })).toBe(
      'setting.azureDevOpsOrganizationTip',
    );
    expect(validate('myorg#frag', { config: { base_url: '' } })).toBe(
      'setting.azureDevOpsOrganizationTip',
    );
    // Triple-slash input parses to host=DefaultCollection per WHATWG URL
    // semantics, so it is accepted as a (single-label) host.
    expect(
      validate('https:///DefaultCollection', { config: { base_url: '' } }),
    ).toBe(true);
    expect(
      validate('https://user:pass@dev.azure.com/myorg', {
        config: { base_url: '' },
      }),
    ).toBe('setting.azureDevOpsPatTip');
  });
});

describe.each([
  ['MySQL', DataSourceKey.MYSQL],
  ['PostgreSQL', DataSourceKey.POSTGRESQL],
])('%s data source', (_label, key) => {
  it('exposes a bounded batch size for large table syncs', () => {
    const fields = getDataSourceFieldsWithExtras(translate, key) as Array<{
      name: string;
      validation?: { min?: number };
    }>;
    const batchSize = fields.find((f) => f.name === 'config.batch_size');

    expect(batchSize?.validation?.min).toBe(1);
    expect(DataSourceFormDefaultValues[key].config).toMatchObject({
      batch_size: 32,
    });
  });
});
