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

import sitemapSvg from '@/assets/svg/data-source/sitemap.svg?raw';
import { FormFieldType } from '@/components/dynamic-form';
import { IconFontFill } from '@/components/icon-font';
import SvgIcon from '@/components/svg-icon';
import { TFunction } from 'i18next';
import { Folder, Mail, Rss, Search } from 'lucide-react';
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import BoxTokenField from '../component/box-token-field';
import GmailTokenField from '../component/gmail-token-field';
import GoogleDriveTokenField from '../component/google-drive-token-field';
import {
  eeDataSourceDefaultValues,
  EeDataSourceFeatureVisibility,
  generateEeDataSourceFormFields,
  generateEeDataSourceInfo,
} from '@/ee/pages/user-setting/data-source/ee-extensions';
import { IDataSourceInfoMap } from '../interface';
import { azureDevOpsConstant } from './azure-devops-constant';
import { bitbucketConstant } from './bitbucket-constant';
import { confluenceConstant } from './confluence-constant';
import { jiraConstant } from './jira-constant';
import { S3Constant } from './s3-constant';
import { seafileConstant } from './seafile-constant';
import { sitemapConstant } from './sitemap-constant';

export enum DataSourceKey {
  CONFLUENCE = 'confluence',
  NOTION = 'notion',
  GOOGLE_DRIVE = 'google_drive',
  GMAIL = 'gmail',
  GOOGLE_CLOUD_STORAGE = 'google_cloud_storage',
  OCI_STORAGE = 'oci_storage',
  S3 = 's3',
  R2 = 'r2',
  JIRA = 'jira',
  BOX = 'box',
  DROPBOX = 'dropbox',
  BITBUCKET = 'bitbucket',
  AZURE_DEVOPS = 'azure_devops',
  GITLAB = 'gitlab',
  GITHUB = 'github',
  MOODLE = 'moodle',
  DISCORD = 'discord',
  TENSORUST = 'tensorust',
  XQUIK = 'xquik',
  ZENDESK = 'zendesk',
  ZOTERO = 'zotero',
  WEBDAV = 'webdav',
  AIRTABLE = 'airtable',
  ASANA = 'asana',
  IMAP = 'imap',
  SEAFILE = 'seafile',
  MYSQL = 'mysql',
  POSTGRESQL = 'postgresql',
  BIGQUERY = 'bigquery',
  REST_API = 'rest_api',
  RSS = 'rss',
  SITEMAP = 'sitemap',
  ONEDRIVE = 'onedrive',
  OUTLOOK = 'outlook',
  SALESFORCE = 'salesforce',
  AZURE_BLOB = 'azure_blob',
  TEAMS = 'teams',
  SLACK = 'slack',
  SHAREPOINT = 'sharepoint',
  MAYDAY = 'mayday',
  TASKADE = 'taskade',
}

export enum DataSourceCategory {
  KnowledgeAndLearning = 'knowledgeAndLearning',
  FileStorage = 'fileStorage',
  ObjectStorage = 'objectStorage',
  MessagingAndEmail = 'messagingAndEmail',
  DevelopmentAndProjectManagement = 'developmentAndProjectManagement',
  BusinessApplications = 'businessApplications',
  DatabasesAndApis = 'databasesAndApis',
  WebAndSocial = 'webAndSocial',
  Other = 'other',
}

export enum RestApiAuthType {
  None = 'none',
  ApiKeyHeader = 'api_key_header',
  Bearer = 'bearer',
  Basic = 'basic',
  OAuth2ClientCredentials = 'oauth2_client_credentials',
}

export enum OAuth2ClientAuthMethod {
  Body = 'body',
  Basic = 'basic',
}

export const DataSourceCategoryGroups: Array<{
  category: DataSourceCategory;
  sources: DataSourceKey[];
}> = [
  {
    category: DataSourceCategory.KnowledgeAndLearning,
    sources: [
      DataSourceKey.NOTION,
      DataSourceKey.CONFLUENCE,
      DataSourceKey.SHAREPOINT,
      DataSourceKey.MOODLE,
      DataSourceKey.ZOTERO,
    ],
  },
  {
    category: DataSourceCategory.FileStorage,
    sources: [
      DataSourceKey.GOOGLE_DRIVE,
      DataSourceKey.ONEDRIVE,
      DataSourceKey.DROPBOX,
      DataSourceKey.BOX,
      DataSourceKey.SEAFILE,
      DataSourceKey.WEBDAV,
    ],
  },
  {
    category: DataSourceCategory.ObjectStorage,
    sources: [
      DataSourceKey.S3,
      DataSourceKey.R2,
      DataSourceKey.GOOGLE_CLOUD_STORAGE,
      DataSourceKey.AZURE_BLOB,
      DataSourceKey.OCI_STORAGE,
    ],
  },
  {
    category: DataSourceCategory.MessagingAndEmail,
    sources: [
      DataSourceKey.SLACK,
      DataSourceKey.TEAMS,
      DataSourceKey.DISCORD,
      DataSourceKey.GMAIL,
      DataSourceKey.OUTLOOK,
      DataSourceKey.IMAP,
    ],
  },
  {
    category: DataSourceCategory.DevelopmentAndProjectManagement,
    sources: [
      DataSourceKey.GITHUB,
      DataSourceKey.GITLAB,
      DataSourceKey.BITBUCKET,
      DataSourceKey.AZURE_DEVOPS,
      DataSourceKey.JIRA,
      DataSourceKey.ASANA,
      DataSourceKey.TASKADE,
    ],
  },
  {
    category: DataSourceCategory.BusinessApplications,
    sources: [
      DataSourceKey.SALESFORCE,
      DataSourceKey.ZENDESK,
      DataSourceKey.AIRTABLE,
      DataSourceKey.MAYDAY,
    ],
  },
  {
    category: DataSourceCategory.DatabasesAndApis,
    sources: [
      DataSourceKey.MYSQL,
      DataSourceKey.POSTGRESQL,
      DataSourceKey.BIGQUERY,
      DataSourceKey.REST_API,
    ],
  },
  {
    category: DataSourceCategory.WebAndSocial,
    sources: [
      DataSourceKey.SITEMAP,
      DataSourceKey.RSS,
      DataSourceKey.TENSORUST,
      DataSourceKey.XQUIK,
    ],
  },
];

type DataSourceFeatureVisibility = {
  syncDeletedFiles?: boolean;
};

type DataSourceFormValues = Record<string, any>;

export const DataSourceFeatureVisibilityMap: Partial<
  Record<DataSourceKey, DataSourceFeatureVisibility>
> = {
  [DataSourceKey.GITHUB]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.GITLAB]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.GOOGLE_DRIVE]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.GMAIL]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.IMAP]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.CONFLUENCE]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.BOX]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.DROPBOX]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.S3]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.R2]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.GOOGLE_CLOUD_STORAGE]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.OCI_STORAGE]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.NOTION]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.DISCORD]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.JIRA]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.BITBUCKET]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.AZURE_DEVOPS]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.AIRTABLE]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.WEBDAV]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.ZENDESK]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.MAYDAY]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.ZOTERO]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.SEAFILE]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.ASANA]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.TASKADE]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.RSS]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.SITEMAP]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.MOODLE]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.ONEDRIVE]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.OUTLOOK]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.SALESFORCE]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.AZURE_BLOB]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.TEAMS]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.SLACK]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.SHAREPOINT]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.MYSQL]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.POSTGRESQL]: {
    syncDeletedFiles: true,
  },
  [DataSourceKey.BIGQUERY]: {
    syncDeletedFiles: true,
  },
  ...EeDataSourceFeatureVisibility,
};

const isDataSourceFeatureVisible = (
  source?: DataSourceKey,
  feature?: keyof DataSourceFeatureVisibility,
) => {
  if (!source || !feature) {
    return false;
  }

  return Boolean(DataSourceFeatureVisibilityMap[source]?.[feature]);
};

export const generateDataSourceInfo = (t: TFunction) => {
  return {
    // Desktop-only source: indexes a folder in place on the host that owns it.
    // The entry exists in both builds so a dataset bound to one still renders
    // its name and icon; only the desktop build can create one.
    ['filesystem']: {
      name: 'Local folder',
      description: t('setting.filesystemDescription'),
      icon: <Folder className="text-text-primary" size={22} />,
    },
    [DataSourceKey.RSS]: {
      name: 'RSS',
      description: t(`setting.${DataSourceKey.RSS}Description`),
      icon: <Rss className="text-text-primary" size={22} />,
    },
    [DataSourceKey.SITEMAP]: {
      name: 'Sitemap',
      description: t(`setting.${DataSourceKey.SITEMAP}Description`),
      icon: (
        <span
          className="flex w-[22px] text-text-primary [&>svg]:h-auto [&>svg]:w-full"
          dangerouslySetInnerHTML={{ __html: sitemapSvg }}
        />
      ),
    },
    [DataSourceKey.GOOGLE_CLOUD_STORAGE]: {
      name: 'Google Cloud Storage',
      description: t(
        `setting.${DataSourceKey.GOOGLE_CLOUD_STORAGE}Description`,
      ),
      icon: <SvgIcon name={'data-source/google-cloud-storage'} width={38} />,
    },
    [DataSourceKey.OCI_STORAGE]: {
      name: 'Oracle Storage',
      description: t(`setting.${DataSourceKey.OCI_STORAGE}Description`),
      icon: <SvgIcon name={'data-source/oracle-storage'} width={38} />,
    },
    [DataSourceKey.R2]: {
      name: 'R2',
      description: t(`setting.${DataSourceKey.R2}Description`),
      icon: <SvgIcon name={'data-source/r2'} width={38} />,
    },
    [DataSourceKey.S3]: {
      name: 'S3',
      description: t(`setting.${DataSourceKey.S3}Description`),
      icon: <SvgIcon name={'data-source/s3'} width={38} />,
    },
    [DataSourceKey.NOTION]: {
      name: 'Notion',
      description: t(`setting.${DataSourceKey.NOTION}Description`),
      icon: <SvgIcon name={'data-source/notion'} width={38} />,
    },
    [DataSourceKey.DISCORD]: {
      name: 'Discord',
      description: t(`setting.${DataSourceKey.DISCORD}Description`),
      icon: <SvgIcon name={'data-source/discord'} width={38} />,
    },
    [DataSourceKey.TENSORUST]: {
      name: 'Tensorust',
      description: t('setting.tensorustDescription'),
      icon: <Search className="text-text-primary" size={22} />,
    },
    [DataSourceKey.XQUIK]: {
      name: 'Xquik',
      description: t(`setting.${DataSourceKey.XQUIK}Description`),
      icon: <Search className="text-text-primary" size={22} />,
    },
    [DataSourceKey.CONFLUENCE]: {
      name: 'Confluence',
      description: t(`setting.${DataSourceKey.CONFLUENCE}Description`),
      icon: <SvgIcon name={'data-source/confluence'} width={38} />,
    },
    [DataSourceKey.GOOGLE_DRIVE]: {
      name: 'Google Drive',
      description: t(`setting.${DataSourceKey.GOOGLE_DRIVE}Description`),
      icon: <SvgIcon name={'data-source/google-drive'} width={38} />,
    },
    [DataSourceKey.GMAIL]: {
      name: 'Gmail',
      description: t(`setting.${DataSourceKey.GMAIL}Description`),
      icon: <SvgIcon name={'data-source/gmail'} width={38} />,
    },
    [DataSourceKey.REST_API]: {
      name: 'REST API',
      description: t(`setting.${DataSourceKey.REST_API}Description`),
      icon: <SvgIcon name={'data-source/rest-api'} width={38} />,
    },
    [DataSourceKey.MOODLE]: {
      name: 'Moodle',
      description: t(`setting.${DataSourceKey.MOODLE}Description`),
      icon: <SvgIcon name={'data-source/moodle'} width={38} />,
    },
    [DataSourceKey.TEAMS]: {
      name: 'Microsoft Teams',
      description: t(`setting.${DataSourceKey.TEAMS}Description`),
      icon: <SvgIcon name={'data-source/teams'} width={38} />,
    },
    [DataSourceKey.SLACK]: {
      name: 'Slack',
      description: t(`setting.${DataSourceKey.SLACK}Description`),
      icon: <SvgIcon name={'data-source/slack'} width={38} />,
    },
    [DataSourceKey.SHAREPOINT]: {
      name: 'SharePoint',
      description: t(`setting.${DataSourceKey.SHAREPOINT}Description`),
      icon: <SvgIcon name={'data-source/sharepoint'} width={38} />,
    },
    [DataSourceKey.JIRA]: {
      name: 'Jira',
      description: t(`setting.${DataSourceKey.JIRA}Description`),
      icon: <SvgIcon name={'data-source/jira'} width={38} />,
    },
    [DataSourceKey.WEBDAV]: {
      name: 'WebDAV',
      description: t(`setting.${DataSourceKey.WEBDAV}Description`),
      icon: <SvgIcon name={'data-source/webdav'} width={38} />,
    },
    [DataSourceKey.DROPBOX]: {
      name: 'Dropbox',
      description: t(`setting.${DataSourceKey.DROPBOX}Description`),
      icon: <SvgIcon name={'data-source/dropbox'} width={38} />,
    },
    [DataSourceKey.BOX]: {
      name: 'Box',
      description: t(`setting.${DataSourceKey.BOX}Description`),
      icon: <SvgIcon name={'data-source/box'} width={38} />,
    },
    [DataSourceKey.AIRTABLE]: {
      name: 'Airtable',
      description: t(`setting.${DataSourceKey.AIRTABLE}Description`),
      icon: <SvgIcon name={'data-source/airtable'} width={38} />,
    },
    [DataSourceKey.GITLAB]: {
      name: 'GitLab',
      description: t(`setting.${DataSourceKey.GITLAB}Description`),
      icon: <SvgIcon name={'data-source/gitlab'} width={38} />,
    },
    [DataSourceKey.ASANA]: {
      name: 'Asana',
      description: t(`setting.${DataSourceKey.ASANA}Description`),
      icon: <SvgIcon name={'data-source/asana'} width={38} />,
    },
    [DataSourceKey.TASKADE]: {
      name: 'Taskade',
      description: t(`setting.${DataSourceKey.TASKADE}Description`),
      icon: <SvgIcon name={'data-source/taskade'} width={38} />,
    },
    [DataSourceKey.GITHUB]: {
      name: 'GitHub',
      description: t(`setting.${DataSourceKey.GITHUB}Description`),
      icon: (
        <IconFontFill
          // name="a-DiscordIconSVGVectorIcon"
          name="GitHub"
          className="text-text-primary size-6"
        ></IconFontFill>
      ),
    },
    [DataSourceKey.IMAP]: {
      name: 'IMAP',
      description: t(`setting.${DataSourceKey.IMAP}Description`),
      icon: <Mail className="text-text-primary" size={22} />,
    },
    [DataSourceKey.BITBUCKET]: {
      name: 'Bitbucket',
      description: t(`setting.${DataSourceKey.BITBUCKET}Description`),
      icon: <SvgIcon name={'data-source/bitbucket'} width={38} />,
    },
    [DataSourceKey.AZURE_DEVOPS]: {
      name: 'Azure DevOps',
      description: t(`setting.${DataSourceKey.AZURE_DEVOPS}Description`),
      icon: <SvgIcon name={'data-source/azure-devops'} width={38} />,
    },
    [DataSourceKey.ZENDESK]: {
      name: 'Zendesk',
      description: t(`setting.${DataSourceKey.ZENDESK}Description`),
      icon: <SvgIcon name={'data-source/zendesk'} width={38} />,
    },
    [DataSourceKey.MAYDAY]: {
      name: 'Mayday',
      description: t(`setting.${DataSourceKey.MAYDAY}Description`),
      icon: <SvgIcon name={'data-source/mayday'} width={38} />,
    },
    [DataSourceKey.ZOTERO]: {
      name: 'Zotero',
      description: t(`setting.${DataSourceKey.ZOTERO}Description`),
      icon: <SvgIcon name={'data-source/zotero'} width={38} />,
    },
    [DataSourceKey.SEAFILE]: {
      name: 'SeaFile',
      description: t(`setting.${DataSourceKey.SEAFILE}Description`),
      icon: <SvgIcon name={'data-source/seafile'} width={38} />,
    },
    [DataSourceKey.MYSQL]: {
      name: 'MySQL',
      description: t(`setting.${DataSourceKey.MYSQL}Description`),
      icon: <SvgIcon name={'data-source/mysql'} width={38} />,
    },
    [DataSourceKey.POSTGRESQL]: {
      name: 'PostgreSQL',
      description: t(`setting.${DataSourceKey.POSTGRESQL}Description`),
      icon: <SvgIcon name={'data-source/postgresql'} width={38} />,
    },
    [DataSourceKey.BIGQUERY]: {
      name: 'BigQuery',
      description: t(`setting.${DataSourceKey.BIGQUERY}Description`),
      icon: <SvgIcon name={'data-source/bigquery'} width={38} />,
    },
    [DataSourceKey.ONEDRIVE]: {
      name: 'OneDrive',
      description: t(`setting.${DataSourceKey.ONEDRIVE}Description`),
      icon: <SvgIcon name={'data-source/onedrive'} width={38} />,
    },
    [DataSourceKey.OUTLOOK]: {
      name: 'Outlook',
      description: t(`setting.${DataSourceKey.OUTLOOK}Description`),
      icon: <SvgIcon name={'data-source/outlook'} width={38} />,
    },
    [DataSourceKey.SALESFORCE]: {
      name: 'Salesforce',
      description: t(`setting.${DataSourceKey.SALESFORCE}Description`),
      icon: <SvgIcon name={'data-source/salesforce'} width={38} />,
    },
    [DataSourceKey.AZURE_BLOB]: {
      name: 'Azure Blob Storage',
      description: t(`setting.${DataSourceKey.AZURE_BLOB}Description`),
      icon: <SvgIcon name={'data-source/azure-blob'} width={38} />,
    },
    ...generateEeDataSourceInfo(t),
    // 'filesystem' is deliberately absent from DataSourceKey: it exists only in
    // the desktop build and has no form fields, so keeping it out of the enum
    // leaves the exhaustive per-source maps untouched.
  } as IDataSourceInfoMap;
};

export const useDataSourceInfo = () => {
  const { t } = useTranslation();
  const [dataSourceInfo, setDataSourceInfo] = useState<IDataSourceInfoMap>(
    generateDataSourceInfo(t) as IDataSourceInfoMap,
  );
  useEffect(() => {
    setDataSourceInfo(generateDataSourceInfo(t));
  }, [t]);
  return { dataSourceInfo };
};

const isPlainObject = (value: unknown): value is DataSourceFormValues =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

export const mergeDataSourceFormValues = (
  ...values: Array<DataSourceFormValues | undefined>
): DataSourceFormValues =>
  values.reduce<DataSourceFormValues>((result, current) => {
    if (!current) {
      return result;
    }

    const next = { ...result };

    Object.entries(current).forEach(([key, value]) => {
      if (isPlainObject(value) && isPlainObject(next[key])) {
        next[key] = mergeDataSourceFormValues(next[key], value);
      } else {
        next[key] = value;
      }
    });

    return next;
  }, {});

export const getDataSourceFormBaseFields = (t: TFunction) => [
  {
    id: 'Id',
    name: 'id',
    type: FormFieldType.Text,
    required: false,
    hidden: true,
  },
  {
    label: t('setting.dataSourceFieldName'),
    name: 'name',
    type: FormFieldType.Text,
    required: true,
    placeholder: 'Name this data source',
    tooltip: t('setting.connectorNameTip'),
  },
  {
    label: t('setting.dataSourceFieldSource'),
    name: 'source',
    type: FormFieldType.Select,
    required: true,
    hidden: true,
    options: Object.keys(DataSourceKey).map((item) => ({
      label: item,
      value: DataSourceKey[item as keyof typeof DataSourceKey],
    })),
  },
];

export const getCommonExtraFields = (t: TFunction, source?: DataSourceKey) => [
  {
    label: t('setting.syncDeletedFiles'),
    name: 'config.sync_deleted_files',
    type: FormFieldType.Switch,
    required: false,
    defaultValue: false,
    horizontal: true,
    valueClassName: 'items-end',
    shouldRender: () => isDataSourceFeatureVisible(source, 'syncDeletedFiles'),
  },
];

export const getCommonExtraDefaultValues = () => ({
  config: {
    sync_deleted_files: false,
  },
});

const generateDataSourceFormFields = (t: TFunction) => ({
  [DataSourceKey.ONEDRIVE]: [
    {
      label: t('setting.dataSourceFieldTenantId'),
      name: 'config.credentials.tenant_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx',
      tooltip: t('setting.onedriveTenantIdTip'),
    },
    {
      label: t('setting.dataSourceFieldClientId'),
      name: 'config.credentials.client_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx',
      tooltip: t('setting.onedriveClientIdTip'),
    },
    {
      label: t('setting.dataSourceFieldClientSecret'),
      name: 'config.credentials.client_secret',
      type: FormFieldType.Password,
      required: true,
      tooltip: t('setting.onedriveClientSecretTip'),
    },
    {
      label: t('setting.dataSourceFieldFolderPathOptional'),
      name: 'config.folder_path',
      type: FormFieldType.Text,
      required: false,
      placeholder: '/Documents/Reports',
      tooltip: t('setting.onedriveFolderPathTip'),
    },
    {
      label: t('setting.dataSourceFieldBatchSize'),
      name: 'config.batch_size',
      type: FormFieldType.Number,
      required: false,
      validation: {
        min: 1,
        message: t('setting.dataSourceValidationMinOne', {
          label: t('setting.dataSourceFieldBatchSize'),
        }),
      },
    },
  ],
  [DataSourceKey.OUTLOOK]: [
    {
      label: t('setting.dataSourceFieldTenantId'),
      name: 'config.credentials.tenant_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx',
      tooltip: t('setting.outlookTenantIdTip'),
    },
    {
      label: t('setting.dataSourceFieldClientId'),
      name: 'config.credentials.client_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx',
      tooltip: t('setting.outlookClientIdTip'),
    },
    {
      label: t('setting.dataSourceFieldClientSecret'),
      name: 'config.credentials.client_secret',
      type: FormFieldType.Password,
      required: true,
      tooltip: t('setting.outlookClientSecretTip'),
    },
    {
      label: t('setting.dataSourceFieldMailFolder'),
      name: 'config.folder',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'inbox',
      tooltip: t('setting.outlookFolderTip'),
    },
    {
      label: t('setting.dataSourceFieldMailboxUserIds'),
      name: 'config.user_ids',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'support@example.com, sales@example.com',
      tooltip: t('setting.outlookUserIdsTip'),
    },
    {
      label: t('setting.dataSourceFieldBatchSize'),
      name: 'config.batch_size',
      type: FormFieldType.Number,
      required: false,
      validation: {
        min: 1,
        message: t('setting.dataSourceValidationMinOne', {
          label: t('setting.dataSourceFieldBatchSize'),
        }),
      },
    },
  ],
  [DataSourceKey.SALESFORCE]: [
    {
      label: t('setting.dataSourceFieldInstanceUrl'),
      name: 'config.credentials.instance_url',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'https://your-domain.my.salesforce.com',
      tooltip: t('setting.salesforceInstanceUrlTip'),
      validation: {
        pattern: /^https:\/\/[a-zA-Z0-9.-]+\.salesforce\.com$/,
        message: t('setting.dataSourceSalesforceInstanceUrlInvalid'),
      },
    },
    {
      label: t('setting.dataSourceFieldClientId'),
      name: 'config.credentials.client_id',
      type: FormFieldType.Text,
      required: true,
      tooltip: t('setting.salesforceClientIdTip'),
    },
    {
      label: t('setting.dataSourceFieldClientSecret'),
      name: 'config.credentials.client_secret',
      type: FormFieldType.Password,
      required: true,
      tooltip: t('setting.salesforceClientSecretTip'),
    },
    {
      label: t('setting.dataSourceFieldObjects'),
      name: 'config.objects',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'Account,Contact,Opportunity,Case,Knowledge__kav',
      tooltip: t('setting.salesforceObjectsTip'),
    },
    {
      label: t('setting.dataSourceFieldApiVersion'),
      name: 'config.api_version',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'v59.0',
      tooltip: t('setting.salesforceApiVersionTip'),
      validation: {
        pattern: /^v\d+\.\d+$/,
        message: t('setting.dataSourceSalesforceApiVersionInvalid'),
      },
    },
    {
      label: t('setting.dataSourceFieldBatchSize'),
      name: 'config.batch_size',
      type: FormFieldType.Number,
      required: false,
      validation: {
        min: 1,
        message: t('setting.dataSourceValidationMinOne', {
          label: t('setting.dataSourceFieldBatchSize'),
        }),
      },
    },
  ],
  [DataSourceKey.AZURE_BLOB]: [
    {
      label: t('setting.dataSourceFieldAuthMode'),
      name: 'config.auth_mode',
      type: FormFieldType.Select,
      required: true,
      options: [
        {
          label: t('setting.dataSourceOptionAccountKey'),
          value: 'account_key',
        },
        {
          label: t('setting.dataSourceOptionConnectionString'),
          value: 'connection_string',
        },
        { label: t('setting.dataSourceOptionSasToken'), value: 'sas_token' },
      ],
      tooltip: t('setting.azureBlobAuthModeTip'),
    },
    {
      label: t('setting.dataSourceFieldAccountName'),
      name: 'config.credentials.account_name',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'mystorageaccount',
      tooltip: t('setting.azureBlobAccountNameTip'),
      shouldRender: (values: any) =>
        values?.config?.auth_mode === 'account_key',
      customValidate: (val: string, values: any) =>
        values?.config?.auth_mode === 'account_key' && !(val ?? '').trim()
          ? t('setting.dataSourceAzureAccountNameRequired')
          : true,
    },
    {
      label: t('setting.dataSourceFieldAccountKey'),
      name: 'config.credentials.account_key',
      type: FormFieldType.Password,
      required: false,
      tooltip: t('setting.azureBlobAccountKeyTip'),
      shouldRender: (values: any) =>
        values?.config?.auth_mode === 'account_key',
      customValidate: (val: string, values: any) =>
        values?.config?.auth_mode === 'account_key' && !val
          ? t('setting.dataSourceAzureAccountKeyRequired')
          : true,
    },
    {
      label: t('setting.dataSourceFieldConnectionString'),
      name: 'config.credentials.connection_string',
      type: FormFieldType.Password,
      required: false,
      tooltip: t('setting.azureBlobConnectionStringTip'),
      shouldRender: (values: any) =>
        values?.config?.auth_mode === 'connection_string',
      customValidate: (val: string, values: any) =>
        values?.config?.auth_mode === 'connection_string' && !val
          ? t('setting.dataSourceAzureConnectionStringRequired')
          : true,
    },
    {
      label: t('setting.dataSourceFieldContainerUrl'),
      name: 'config.credentials.container_url',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'https://account.blob.core.windows.net/container',
      tooltip: t('setting.azureBlobContainerUrlTip'),
      shouldRender: (values: any) => values?.config?.auth_mode === 'sas_token',
      customValidate: (val: string, values: any) =>
        values?.config?.auth_mode === 'sas_token' && !(val ?? '').trim()
          ? t('setting.dataSourceAzureContainerUrlRequired')
          : true,
    },
    {
      label: t('setting.dataSourceFieldSasToken'),
      name: 'config.credentials.sas_token',
      type: FormFieldType.Password,
      required: false,
      tooltip: t('setting.azureBlobSasTokenTip'),
      shouldRender: (values: any) => values?.config?.auth_mode === 'sas_token',
      customValidate: (val: string, values: any) =>
        values?.config?.auth_mode === 'sas_token' && !val
          ? t('setting.dataSourceAzureSasTokenRequired')
          : true,
    },
    {
      label: t('setting.dataSourceFieldContainerName'),
      name: 'config.credentials.container_name',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'my-container',
      tooltip: t('setting.azureBlobContainerNameTip'),
      shouldRender: (values: any) =>
        values?.config?.auth_mode === 'account_key' ||
        values?.config?.auth_mode === 'connection_string',
      customValidate: (val: string, values: any) => {
        const mode = values?.config?.auth_mode;
        if (
          (mode === 'account_key' || mode === 'connection_string') &&
          !(val ?? '').trim()
        ) {
          return t('setting.dataSourceAzureContainerNameRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldPrefixOptional'),
      name: 'config.prefix',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'documents/reports/',
      tooltip: t('setting.azureBlobPrefixTip'),
    },
    {
      label: t('setting.dataSourceFieldBatchSize'),
      name: 'config.batch_size',
      type: FormFieldType.Number,
      required: false,
      validation: {
        min: 1,
        message: t('setting.dataSourceValidationMinOne', {
          label: t('setting.dataSourceFieldBatchSize'),
        }),
      },
    },
  ],
  [DataSourceKey.RSS]: [
    {
      label: t('setting.dataSourceFieldFeedUrl'),
      name: 'config.feed_url',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'https://example.com/feed.xml',
    },
    {
      label: t('setting.dataSourceFieldBatchSize'),
      name: 'config.batch_size',
      type: FormFieldType.Number,
      required: false,
      validation: {
        min: 1,
        message: t('setting.dataSourceValidationMinOne', {
          label: t('setting.dataSourceFieldBatchSize'),
        }),
      },
    },
  ],
  [DataSourceKey.SITEMAP]: sitemapConstant(t),
  [DataSourceKey.GOOGLE_CLOUD_STORAGE]: [
    {
      label: t('setting.dataSourceFieldGcsAccessKeyId'),
      name: 'config.credentials.access_key_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'GOOG1EXAMPLE',
    },
    {
      label: t('setting.dataSourceFieldGcsSecretAccessKey'),
      name: 'config.credentials.secret_access_key',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'HMAC secret access key',
    },
    {
      label: t('setting.dataSourceFieldBucketName'),
      name: 'config.bucket_name',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'my-bucket',
    },
  ],
  [DataSourceKey.OCI_STORAGE]: [
    {
      label: t('setting.dataSourceFieldOciNamespace'),
      name: 'config.credentials.namespace',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'mytenancy',
    },
    {
      label: t('setting.dataSourceFieldOciRegion'),
      name: 'config.credentials.region',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'us-ashburn-1',
    },
    {
      label: t('setting.dataSourceFieldOciAccessKeyId'),
      name: 'config.credentials.access_key_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'Access key ID',
    },
    {
      label: t('setting.dataSourceFieldOciSecretAccessKey'),
      name: 'config.credentials.secret_access_key',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'Secret access key',
    },
    {
      label: t('setting.dataSourceFieldBucketName'),
      name: 'config.bucket_name',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'my-bucket',
    },
  ],
  [DataSourceKey.R2]: [
    {
      label: t('setting.dataSourceFieldR2AccountId'),
      name: 'config.credentials.account_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: '32-character account ID',
    },
    {
      label: t('setting.dataSourceFieldR2AccessKeyId'),
      name: 'config.credentials.r2_access_key_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'R2 access key ID',
    },
    {
      label: t('setting.dataSourceFieldR2SecretAccessKey'),
      name: 'config.credentials.r2_secret_access_key',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'R2 secret access key',
    },
    {
      label: t('setting.dataSourceFieldBucketName'),
      name: 'config.bucket_name',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'my-bucket',
    },
  ],
  [DataSourceKey.S3]: S3Constant(t),
  [DataSourceKey.NOTION]: [
    {
      label: t('setting.dataSourceFieldNotionIntegrationToken'),
      name: 'config.credentials.notion_integration_token',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'Notion integration token',
    },
    {
      label: t('setting.dataSourceFieldRootPageId'),
      name: 'config.root_page_id',
      type: FormFieldType.Text,
      required: false,
      placeholder: '32-character page ID',
    },
  ],
  [DataSourceKey.DISCORD]: [
    {
      label: t('setting.dataSourceFieldDiscordBotToken'),
      name: 'config.credentials.discord_bot_token',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'Discord bot token',
    },
    {
      label: t('setting.dataSourceFieldServerIds'),
      name: 'config.server_ids',
      type: FormFieldType.Tag,
      required: false,
      placeholder: '123456789012345678',
    },
    {
      label: t('setting.dataSourceFieldChannels'),
      name: 'config.channels',
      type: FormFieldType.Tag,
      required: false,
      placeholder: 'general',
    },
  ],
  [DataSourceKey.TENSORUST]: [
    {
      label: t('setting.tensorustProduct'),
      name: 'config.product',
      type: FormFieldType.Select,
      required: true,
      options: [
        { label: t('setting.tensorustJobs'), value: 'linkedin-jobs' },
        { label: t('setting.tensorustPosts'), value: 'instagram-posts' },
      ],
      defaultValue: 'linkedin-jobs',
    },
    {
      label: t('setting.tensorustQuery'),
      name: 'config.query',
      type: FormFieldType.Text,
      required: true,
      tooltip: t('setting.tensorustQueryTip'),
    },
    {
      label: t('setting.tensorustMarket'),
      name: 'config.location',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'Berlin',
      shouldRender: (values: DataSourceFormValues) =>
        values?.config?.product === 'linkedin-jobs',
    },
    {
      label: t('setting.tensorustLink'),
      tooltip: t('setting.tensorustLinkTip'),
      name: 'config.browser_link',
      type: FormFieldType.Switch,
      defaultValue: false,
      horizontal: true,
      valueClassName: 'items-end',
    },
  ],
  [DataSourceKey.XQUIK]: [
    {
      label: t('setting.dataSourceFieldXquikApiKey'),
      name: 'config.credentials.xquik_api_key',
      type: FormFieldType.Password,
      required: true,
      tooltip: t('setting.xquikApiKeyTip'),
    },
    {
      label: t('setting.dataSourceFieldXquikQuery'),
      name: 'config.query',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'ragflow lang:en',
      tooltip: t('setting.xquikQueryTip'),
    },
    {
      label: t('setting.dataSourceFieldXquikQueryType'),
      name: 'config.query_type',
      type: FormFieldType.Select,
      required: true,
      options: [
        { label: 'Latest', value: 'Latest' },
        { label: 'Top', value: 'Top' },
      ],
      defaultValue: 'Latest',
    },
    {
      label: t('setting.dataSourceFieldXquikPageSize'),
      name: 'config.page_size',
      type: FormFieldType.Number,
      required: true,
      defaultValue: 100,
      tooltip: t('setting.xquikPageSizeTip'),
      validation: {
        min: 1,
        max: 10000,
        message: t('setting.xquikPageSizeValidation'),
      },
    },
    {
      label: t('setting.dataSourceFieldMaxPages'),
      name: 'config.max_pages',
      type: FormFieldType.Number,
      required: true,
      defaultValue: 10,
      tooltip: t('setting.xquikMaxPagesTip'),
      validation: {
        min: 1,
        max: 1000,
        message: t('setting.xquikMaxPagesValidation'),
      },
    },
    {
      label: t('setting.dataSourceFieldBatchSize'),
      name: 'config.batch_size',
      type: FormFieldType.Number,
      required: false,
      defaultValue: 32,
      validation: {
        min: 1,
        message: t('setting.dataSourceValidationMinOne', {
          label: t('setting.dataSourceFieldBatchSize'),
        }),
      },
    },
  ],

  [DataSourceKey.CONFLUENCE]: confluenceConstant(t),
  [DataSourceKey.GOOGLE_DRIVE]: [
    {
      label: t('setting.dataSourceFieldPrimaryAdminEmail'),
      name: 'config.credentials.google_primary_admin',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'admin@example.com',
      tooltip: t('setting.google_drivePrimaryAdminTip'),
    },
    {
      label: t('setting.dataSourceFieldOauthTokenJson'),
      name: 'config.credentials.google_tokens',
      type: FormFieldType.Textarea,
      required: true,
      render: (fieldProps: any) => (
        <GoogleDriveTokenField
          value={fieldProps.value}
          onChange={fieldProps.onChange}
        />
      ),
      tooltip: t('setting.google_driveTokenTip'),
    },
    {
      label: t('setting.dataSourceFieldMyDriveEmails'),
      name: 'config.my_drive_emails',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'user1@example.com,user2@example.com',
      tooltip: t('setting.google_driveMyDriveEmailsTip'),
    },
    {
      label: t('setting.dataSourceFieldSharedFolderUrls'),
      name: 'config.shared_folder_urls',
      type: FormFieldType.Textarea,
      required: true,
      placeholder:
        'https://drive.google.com/drive/folders/XXXXX,https://drive.google.com/drive/folders/YYYYY',
      tooltip: t('setting.google_driveSharedFoldersTip'),
    },
    // The fields below are intentionally disabled for now. Uncomment them when we
    // reintroduce shared drive controls or advanced impersonation options.
    // {
    //   label: 'Shared Drive URLs',
    //   name: 'config.shared_drive_urls',
    //   type: FormFieldType.Text,
    //   required: false,
    //   placeholder:
    //     'Optional: comma-separated shared drive links if you want to include them.',
    // },
    // {
    //   label: 'Specific User Emails',
    //   name: 'config.specific_user_emails',
    //   type: FormFieldType.Text,
    //   required: false,
    //   placeholder:
    //     'Optional: comma-separated list of users to impersonate (overrides defaults).',
    // },
    // {
    //      label: 'Include My Drive',
    //      name: 'config.include_my_drives',
    //      type: FormFieldType.Checkbox,
    //      required: false,
    //      defaultValue: true,
    // },
    // {
    //   label: 'Include Shared Drives',
    //   name: 'config.include_shared_drives',
    //   type: FormFieldType.Checkbox,
    //   required: false,
    //   defaultValue: false,
    // },
    // {
    //   label: 'Include “Shared with me”',
    //   name: 'config.include_files_shared_with_me',
    //   type: FormFieldType.Checkbox,
    //   required: false,
    //   defaultValue: false,
    // },
    // {
    //   label: 'Allow Images',
    //   name: 'config.allow_images',
    //   type: FormFieldType.Checkbox,
    //   required: false,
    //   defaultValue: false,
    // },
    {
      label: '',
      name: 'config.credentials.authentication_method',
      type: FormFieldType.Text,
      required: false,
      hidden: true,
      defaultValue: 'uploaded',
    },
  ],
  [DataSourceKey.GMAIL]: [
    {
      label: t('setting.dataSourceFieldPrimaryAdminEmail'),
      name: 'config.credentials.google_primary_admin',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'admin@example.com',
      tooltip: t('setting.gmailPrimaryAdminTip'),
    },
    {
      label: t('setting.dataSourceFieldOauthTokenJson'),
      name: 'config.credentials.google_tokens',
      type: FormFieldType.Textarea,
      required: true,
      render: (fieldProps: any) => (
        <GmailTokenField
          value={fieldProps.value}
          onChange={fieldProps.onChange}
        />
      ),
      tooltip: t('setting.gmailTokenTip'),
    },
    {
      label: '',
      name: 'config.credentials.authentication_method',
      type: FormFieldType.Text,
      required: false,
      hidden: true,
      defaultValue: 'uploaded',
    },
  ],
  [DataSourceKey.MOODLE]: [
    {
      label: t('setting.dataSourceFieldMoodleUrl'),
      name: 'config.moodle_url',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'https://moodle.example.com',
    },
    {
      label: t('setting.dataSourceFieldApiToken'),
      name: 'config.credentials.moodle_token',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'Moodle web service token',
    },
  ],
  [DataSourceKey.TEAMS]: [
    {
      label: t('setting.dataSourceFieldTenantId'),
      name: 'config.credentials.tenant_id',
      type: FormFieldType.Text,
      required: true,
      tooltip: t('setting.teamsTenantIdTip'),
    },
    {
      label: t('setting.dataSourceFieldClientId'),
      name: 'config.credentials.client_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx',
    },
    {
      label: t('setting.dataSourceFieldClientSecret'),
      name: 'config.credentials.client_secret',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'Client secret from your app registration',
    },
  ],
  [DataSourceKey.SLACK]: [
    {
      label: t('setting.dataSourceFieldSlackBotToken'),
      name: 'config.credentials.slack_bot_token',
      type: FormFieldType.Password,
      required: true,
      tooltip: t('setting.slackBotTokenTip'),
    },
    {
      label: t('setting.dataSourceFieldChannels'),
      name: 'config.channels',
      type: FormFieldType.Tag,
      required: false,
      placeholder: 'general',
      tooltip: t('setting.slackChannelsTip'),
    },
  ],
  [DataSourceKey.SHAREPOINT]: [
    {
      label: t('setting.dataSourceFieldSiteUrl'),
      name: 'config.credentials.site_url',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'https://contoso.sharepoint.com/sites/MySite',
      tooltip: t('setting.sharepointSiteUrlTip'),
    },
    {
      label: t('setting.dataSourceFieldTenantId'),
      name: 'config.credentials.tenant_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx',
    },
    {
      label: t('setting.dataSourceFieldClientId'),
      name: 'config.credentials.client_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx',
    },
    {
      label: t('setting.dataSourceFieldClientSecret'),
      name: 'config.credentials.client_secret',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'Client secret from your app registration',
    },
  ],
  [DataSourceKey.JIRA]: jiraConstant(t),
  [DataSourceKey.WEBDAV]: [
    {
      label: t('setting.dataSourceFieldWebdavServerUrl'),
      name: 'config.base_url',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'https://webdav.example.com',
    },
    {
      label: t('setting.dataSourceFieldUsername'),
      name: 'config.credentials.username',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'account username',
    },
    {
      label: t('setting.dataSourceFieldPassword'),
      name: 'config.credentials.password',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'account password',
    },
    {
      label: t('setting.dataSourceFieldRemotePath'),
      name: 'config.remote_path',
      type: FormFieldType.Text,
      required: false,
      placeholder: '/',
      tooltip: t('setting.webdavRemotePathTip'),
    },
    {
      label: 'Custom CA Certificate Path',
      name: 'config.ca_cert_path',
      type: FormFieldType.Text,
      required: false,
      placeholder: '/etc/ssl/certs/webdav-ca.pem',
      tooltip: t('setting.webdavCaCertPathTip'),
    },
  ],
  [DataSourceKey.DROPBOX]: [
    {
      label: t('setting.dataSourceFieldAccessToken'),
      name: 'config.credentials.dropbox_access_token',
      type: FormFieldType.Password,
      required: true,
      tooltip: t('setting.dropboxAccessTokenTip'),
    },
    {
      label: t('setting.dataSourceFieldBatchSize'),
      name: 'config.batch_size',
      type: FormFieldType.Number,
      required: false,
      placeholder: 'Defaults to 2',
    },
  ],
  [DataSourceKey.BOX]: [
    {
      label: t('setting.dataSourceFieldBoxOauthConfiguration'),
      name: 'config.credentials.box_tokens',
      type: FormFieldType.Textarea,
      required: true,
      render: (fieldProps: any) => (
        <BoxTokenField
          value={fieldProps.value}
          onChange={fieldProps.onChange}
          placeholder='{ "client_id": "...", "client_secret": "...", "redirect_uri": "..." }'
        />
      ),
    },
    {
      label: t('setting.dataSourceFieldFolderId'),
      name: 'config.folder_id',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'Defaults root',
    },
  ],
  [DataSourceKey.AIRTABLE]: [
    {
      label: t('setting.dataSourceFieldAccessToken'),
      name: 'config.credentials.airtable_access_token',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'Airtable personal access token',
    },
    {
      label: t('setting.dataSourceFieldBaseId'),
      name: 'config.base_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'appXXXXXXXXXXXXXX',
    },
    {
      label: t('setting.dataSourceFieldTableNameOrId'),
      name: 'config.table_name_or_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'Tasks',
    },
  ],
  [DataSourceKey.GITLAB]: [
    {
      label: t('setting.dataSourceFieldProjectOwner'),
      name: 'config.project_owner',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'group-or-username',
    },
    {
      label: t('setting.dataSourceFieldProjectName'),
      name: 'config.project_name',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'project-name',
    },
    {
      label: t('setting.dataSourceFieldGitlabPersonalAccessToken'),
      name: 'config.credentials.gitlab_access_token',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'glpat-...',
    },
    {
      label: t('setting.dataSourceFieldGitlabUrl'),
      name: 'config.gitlab_url',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'https://gitlab.com',
    },
    {
      label: t('setting.dataSourceIncludeMergeRequests'),
      name: 'config.include_mrs',
      type: FormFieldType.Switch,
      required: false,
      defaultValue: true,
      horizontal: true,
      valueClassName: 'items-end',
    },
    {
      label: t('setting.dataSourceIncludeIssues'),
      name: 'config.include_issues',
      type: FormFieldType.Switch,
      required: false,
      defaultValue: true,
      horizontal: true,
      valueClassName: 'items-end',
    },
    {
      label: t('setting.dataSourceIncludeCodeFiles'),
      name: 'config.include_code_files',
      type: FormFieldType.Switch,
      required: false,
      defaultValue: true,
      horizontal: true,
      valueClassName: 'items-end',
    },
  ],
  [DataSourceKey.ASANA]: [
    {
      label: t('setting.dataSourceFieldApiToken'),
      name: 'config.credentials.asana_api_token_secret',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'Asana personal access token',
    },
    {
      label: t('setting.dataSourceFieldWorkspaceId'),
      name: 'config.asana_workspace_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: '1234567890123456',
    },
    {
      label: t('setting.dataSourceFieldProjectIds'),
      name: 'config.asana_project_ids',
      type: FormFieldType.Text,
      required: false,
      placeholder: '1234567890123456, 9876543210987654',
    },
    {
      label: t('setting.dataSourceFieldTeamId'),
      name: 'config.asana_team_id',
      type: FormFieldType.Text,
      required: false,
      placeholder: '1234567890123456',
    },
  ],
  [DataSourceKey.TASKADE]: [
    {
      label: t('setting.dataSourceFieldTaskadeToken'),
      name: 'config.credentials.taskade_api_token',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'tskdp_...',
      tooltip: t('setting.dataSourceFieldTaskadeTokenTip'),
    },
    {
      label: t('setting.dataSourceFieldTaskadeWorkspaceIds'),
      name: 'config.workspace_ids',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'abc123def456ghi7, xyz987uvw654rst3',
      tooltip: t('setting.dataSourceFieldTaskadeWorkspaceIdsTip'),
    },
    {
      label: t('setting.dataSourceFieldTaskadeIncludeNotes'),
      name: 'config.include_notes',
      type: FormFieldType.Switch,
      required: false,
      defaultValue: true,
      horizontal: true,
      valueClassName: 'items-end',
      tooltip: t('setting.dataSourceFieldTaskadeIncludeNotesTip'),
    },
  ],
  [DataSourceKey.GITHUB]: [
    {
      label: t('setting.dataSourceFieldRepositoryOwner'),
      name: 'config.repository_owner',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'octocat',
    },
    {
      label: t('setting.dataSourceFieldRepositoryName'),
      name: 'config.repository_name',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'hello-world',
    },
    {
      label: t('setting.dataSourceFieldGithubAccessToken'),
      name: 'config.credentials.github_access_token',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'GitHub personal access token',
    },
    {
      label: t('setting.dataSourceIncludePullRequests'),
      name: 'config.include_pull_requests',
      type: FormFieldType.Switch,
      required: false,
      defaultValue: true,
      horizontal: true,
      valueClassName: 'items-end',
    },
    {
      label: t('setting.dataSourceFieldIncludeIssues'),
      name: 'config.include_issues',
      type: FormFieldType.Switch,
      required: false,
      defaultValue: true,
      horizontal: true,
      valueClassName: 'items-end',
    },
  ],
  [DataSourceKey.IMAP]: [
    {
      label: t('setting.dataSourceFieldUsername'),
      name: 'config.credentials.imap_username',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'you@example.com',
    },
    {
      label: t('setting.dataSourceFieldPassword'),
      name: 'config.credentials.imap_password',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'Mailbox app password',
    },
    {
      label: t('setting.dataSourceFieldHost'),
      name: 'config.imap_host',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'imap.example.com',
    },
    {
      label: t('setting.dataSourceFieldPort'),
      name: 'config.imap_port',
      type: FormFieldType.Number,
      required: true,
      placeholder: '993',
    },
    {
      label: t('setting.dataSourceFieldMailboxes'),
      name: 'config.imap_mailbox',
      type: FormFieldType.Tag,
      required: false,
      placeholder: 'INBOX',
    },
    {
      label: t('setting.dataSourceFieldPollRange'),
      name: 'config.poll_range',
      type: FormFieldType.Number,
      required: false,
    },
  ],
  [DataSourceKey.BITBUCKET]: bitbucketConstant(t),
  [DataSourceKey.AZURE_DEVOPS]: azureDevOpsConstant(t),
  [DataSourceKey.ZENDESK]: [
    {
      label: t('setting.dataSourceFieldZendeskDomain'),
      name: 'config.credentials.zendesk_subdomain',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'your-subdomain',
    },
    {
      label: t('setting.dataSourceFieldZendeskEmail'),
      name: 'config.credentials.zendesk_email',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'agent@example.com',
    },
    {
      label: t('setting.dataSourceFieldZendeskToken'),
      name: 'config.credentials.zendesk_token',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'Zendesk API token',
    },
    {
      label: t('setting.dataSourceFieldContent'),
      name: 'config.zendesk_content_type',
      type: FormFieldType.RadioGroup,
      required: true,
      options: [
        { label: t('setting.dataSourceOptionArticles'), value: 'articles' },
        { label: t('setting.dataSourceOptionTickets'), value: 'tickets' },
      ],
    },
  ],
  [DataSourceKey.MAYDAY]: [
    {
      label: t('setting.dataSourceFieldMaydayClientId'),
      name: 'config.credentials.client_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'OAuth client ID',
    },
    {
      label: t('setting.dataSourceFieldMaydayClientSecret'),
      name: 'config.credentials.client_secret',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'OAuth client secret',
    },
    {
      label: t('setting.dataSourceFieldMaydayBaseUrl'),
      name: 'config.base_url',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'https://public-api.mayday.fr',
    },
    {
      label: t('setting.dataSourceFieldMaydayTokenUrl'),
      name: 'config.token_url',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'https://public-api.mayday.fr/auth/oauth2/token',
    },
    {
      label: t('setting.dataSourceFieldMaydayCollections'),
      name: 'config.collections',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'Billing, 64b7f0c2a1b2c3d4e5f60718',
      tooltip: t('setting.dataSourceFieldMaydayCollectionsTip'),
    },
    {
      label: t('setting.dataSourceFieldMaydayLanguages'),
      name: 'config.languages',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'fr-fr, en-gb',
      tooltip: t('setting.dataSourceFieldMaydayLanguagesTip'),
    },
  ],
  [DataSourceKey.ZOTERO]: [
    {
      label: t('setting.dataSourceFieldZoteroUserId'),
      name: 'config.zotero_user_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: '12345678',
      tooltip: t('setting.zoteroUserIdTip'),
    },
    {
      label: t('setting.dataSourceFieldZoteroApiKey'),
      name: 'config.credentials.zotero_api_key',
      type: FormFieldType.Password,
      required: true,
      tooltip: t('setting.zoteroApiKeyTip'),
    },
    {
      label: t('setting.dataSourceFieldZoteroStorageMode'),
      name: 'config.storage_mode',
      type: FormFieldType.RadioGroup,
      required: true,
      options: [
        {
          label: t('setting.dataSourceOptionZoteroCloudStorage'),
          value: 'zotero_storage',
        },
        {
          label: t('setting.dataSourceOptionZoteroWebdav'),
          value: 'webdav',
        },
      ],
      tooltip: t('setting.zoteroStorageModeTip'),
    },
    {
      label: t('setting.dataSourceFieldWebdavServerUrl'),
      name: 'config.webdav_url',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'https://webdav.example.com',
      tooltip: t('setting.zoteroWebdavUrlTip'),
      shouldRender: (formValues: any) =>
        formValues?.config?.storage_mode === 'webdav',
      customValidate: (val: string, formValues: any) => {
        if (formValues?.config?.storage_mode === 'webdav' && !val?.trim()) {
          return t('setting.zoteroWebdavUrlRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldZoteroWebdavUsername'),
      name: 'config.credentials.webdav_username',
      type: FormFieldType.Text,
      required: false,
      tooltip: t('setting.zoteroWebdavUsernameTip'),
      shouldRender: (formValues: any) =>
        formValues?.config?.storage_mode === 'webdav',
      customValidate: (val: string, formValues: any) => {
        if (formValues?.config?.storage_mode === 'webdav' && !val?.trim()) {
          return t('setting.zoteroWebdavUsernameRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldZoteroWebdavPassword'),
      name: 'config.credentials.webdav_password',
      type: FormFieldType.Password,
      required: false,
      tooltip: t('setting.zoteroWebdavPasswordTip'),
      shouldRender: (formValues: any) =>
        formValues?.config?.storage_mode === 'webdav',
      customValidate: (val: string, formValues: any) => {
        if (formValues?.config?.storage_mode === 'webdav' && !val?.trim()) {
          return t('setting.zoteroWebdavPasswordRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldBatchSize'),
      name: 'config.batch_size',
      type: FormFieldType.Number,
      required: false,
      placeholder: '4',
    },
  ],
  [DataSourceKey.SEAFILE]: seafileConstant(t),
  [DataSourceKey.MYSQL]: [
    {
      label: t('setting.dataSourceFieldHost'),
      name: 'config.host',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'localhost',
    },
    {
      label: t('setting.dataSourceFieldPort'),
      name: 'config.port',
      type: FormFieldType.Number,
      required: true,
      placeholder: '3306',
    },
    {
      label: t('setting.dataSourceFieldDatabase'),
      name: 'config.database',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'my_database',
    },
    {
      label: t('setting.dataSourceFieldUsername'),
      name: 'config.credentials.username',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'db_user',
    },
    {
      label: t('setting.dataSourceFieldPassword'),
      name: 'config.credentials.password',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'Database password',
    },
    {
      label: t('setting.dataSourceFieldSqlQuery'),
      name: 'config.query',
      type: FormFieldType.Textarea,
      required: false,
      placeholder: 'Leave empty to load all tables',
      tooltip: t('setting.mysqlQueryTip'),
    },
    {
      label: t('setting.dataSourceFieldContentColumns'),
      name: 'config.content_columns',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'title,description,content',
      tooltip: t('setting.mysqlContentColumnsTip'),
    },
    {
      label: t('setting.dataSourceFieldMetadataColumns'),
      name: 'config.metadata_columns',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'id,category,status',
      tooltip: t('setting.mysqlMetadataColumnsTip'),
    },
    {
      label: t('setting.dataSourceFieldIdColumn'),
      name: 'config.id_column',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'id',
      tooltip: t('setting.mysqlIdColumnTip'),
    },
    {
      label: t('setting.dataSourceFieldTimestampColumn'),
      name: 'config.timestamp_column',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'updated_at',
      tooltip: t('setting.mysqlTimestampColumnTip'),
    },
    {
      label: 'File Extension',
      name: 'config.file_extension',
      type: FormFieldType.Text,
      required: false,
      placeholder: '.txt',
      tooltip: t('setting.mysqlFileExtensionTip'),
    },
    {
      label: t('setting.dataSourceFieldBatchSize'),
      name: 'config.batch_size',
      type: FormFieldType.Number,
      required: false,
      placeholder: '2',
      validation: {
        min: 1,
        message: t('setting.dataSourceValidationMinOne', {
          label: t('setting.dataSourceFieldBatchSize'),
        }),
      },
    },
  ],
  [DataSourceKey.POSTGRESQL]: [
    {
      label: t('setting.dataSourceFieldHost'),
      name: 'config.host',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'localhost',
    },
    {
      label: t('setting.dataSourceFieldPort'),
      name: 'config.port',
      type: FormFieldType.Number,
      required: true,
      placeholder: '5432',
    },
    {
      label: t('setting.dataSourceFieldDatabase'),
      name: 'config.database',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'my_database',
    },
    {
      label: t('setting.dataSourceFieldUsername'),
      name: 'config.credentials.username',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'db_user',
    },
    {
      label: t('setting.dataSourceFieldPassword'),
      name: 'config.credentials.password',
      type: FormFieldType.Password,
      required: true,
      placeholder: 'Database password',
    },
    {
      label: t('setting.dataSourceFieldSqlQuery'),
      name: 'config.query',
      type: FormFieldType.Textarea,
      required: false,
      placeholder: 'Leave empty to load all tables',
      tooltip: t('setting.postgresqlQueryTip'),
    },
    {
      label: t('setting.dataSourceFieldContentColumns'),
      name: 'config.content_columns',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'title,description,content',
      tooltip: t('setting.postgresqlContentColumnsTip'),
    },
    {
      label: t('setting.dataSourceFieldMetadataColumns'),
      name: 'config.metadata_columns',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'id,category,status',
      tooltip: t('setting.postgresqlMetadataColumnsTip'),
    },
    {
      label: t('setting.dataSourceFieldIdColumn'),
      name: 'config.id_column',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'id',
      tooltip: t('setting.postgresqlIdColumnTip'),
    },
    {
      label: t('setting.dataSourceFieldTimestampColumn'),
      name: 'config.timestamp_column',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'updated_at',
      tooltip: t('setting.postgresqlTimestampColumnTip'),
    },
    {
      label: 'File Extension',
      name: 'config.file_extension',
      type: FormFieldType.Text,
      required: false,
      placeholder: '.txt',
      tooltip: t('setting.postgresqlFileExtensionTip'),
    },
    {
      label: t('setting.dataSourceFieldBatchSize'),
      name: 'config.batch_size',
      type: FormFieldType.Number,
      required: false,
      placeholder: '2',
      validation: {
        min: 1,
        message: t('setting.dataSourceValidationMinOne', {
          label: t('setting.dataSourceFieldBatchSize'),
        }),
      },
    },
  ],
  [DataSourceKey.BIGQUERY]: [
    {
      label: t('setting.dataSourceFieldProjectId'),
      name: 'config.project_id',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'my-gcp-project',
      tooltip: t('setting.bigqueryProjectIdTip'),
    },
    {
      label: t('setting.dataSourceFieldLocation'),
      name: 'config.location',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'US',
      tooltip: t('setting.bigqueryLocationTip'),
    },
    {
      label: t('setting.dataSourceFieldServiceAccountJson'),
      name: 'config.credentials.service_account_json',
      type: FormFieldType.Password,
      required: true,
      placeholder: '{ "type": "service_account", "project_id": "...", ... }',
      tooltip: t('setting.bigqueryServiceAccountJsonTip'),
    },
    {
      label: t('setting.dataSourceFieldDatasetId'),
      name: 'config.dataset_id',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'analytics',
      tooltip: t('setting.bigqueryDatasetIdTip'),
      customValidate: (val: string, values: any) => {
        const hasQuery = !!(values?.config?.query ?? '').trim();
        const hasTable = !!(values?.config?.table_id ?? '').trim();
        if (!hasQuery && !((val ?? '').trim() && hasTable)) {
          return t('setting.dataSourceBigqueryDatasetIdRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldTableId'),
      name: 'config.table_id',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'customers',
      tooltip: t('setting.bigqueryTableIdTip'),
      customValidate: (val: string, values: any) => {
        const hasQuery = !!(values?.config?.query ?? '').trim();
        const hasDataset = !!(values?.config?.dataset_id ?? '').trim();
        if (!hasQuery && !(hasDataset && (val ?? '').trim())) {
          return t('setting.dataSourceBigqueryTableIdRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldSqlQuery'),
      name: 'config.query',
      type: FormFieldType.Textarea,
      required: false,
      placeholder: 'Leave empty to use Dataset ID + Table ID',
      tooltip: t('setting.bigqueryQueryTip'),
      customValidate: (val: string, values: any) => {
        const hasQuery = !!(val ?? '').trim();
        const hasDataset = !!(values?.config?.dataset_id ?? '').trim();
        const hasTable = !!(values?.config?.table_id ?? '').trim();
        if (!hasQuery && !(hasDataset && hasTable)) {
          return t('setting.dataSourceBigqueryQueryRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldContentColumns'),
      name: 'config.content_columns',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'name,description,notes',
      tooltip: t('setting.bigqueryContentColumnsTip'),
    },
    {
      label: t('setting.dataSourceFieldMetadataColumns'),
      name: 'config.metadata_columns',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'customer_id,status,region',
      tooltip: t('setting.bigqueryMetadataColumnsTip'),
    },
    {
      label: t('setting.dataSourceFieldIdColumn'),
      name: 'config.id_column',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'customer_id',
      tooltip: t('setting.bigqueryIdColumnTip'),
    },
    {
      label: t('setting.dataSourceFieldTimestampColumn'),
      name: 'config.timestamp_column',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'updated_at',
      tooltip: t('setting.bigqueryTimestampColumnTip'),
    },
    {
      label: t('setting.dataSourceFieldMaxBytesBilled'),
      name: 'config.maximum_bytes_billed',
      type: FormFieldType.Number,
      required: false,
      placeholder: '1073741824',
      tooltip: t('setting.bigqueryMaximumBytesBilledTip'),
      validation: {
        min: 1,
        message: t('setting.dataSourceValidationMinOne', {
          label: t('setting.dataSourceFieldMaxBytesBilled'),
        }),
      },
    },
    {
      label: t('setting.dataSourceFieldJobTimeout'),
      name: 'config.job_timeout_ms',
      type: FormFieldType.Number,
      required: false,
      placeholder: '300000',
      tooltip: t('setting.bigqueryJobTimeoutMsTip'),
      validation: {
        min: 1,
        message: t('setting.dataSourceValidationMinOne', {
          label: t('setting.dataSourceFieldJobTimeout'),
        }),
      },
    },
    {
      label: t('setting.dataSourceFieldPageSize'),
      name: 'config.page_size',
      type: FormFieldType.Number,
      required: false,
      placeholder: '1000',
      validation: {
        min: 1,
        message: t('setting.dataSourceValidationMinOne', {
          label: t('setting.dataSourceFieldPageSize'),
        }),
      },
    },
    {
      label: t('setting.dataSourceFieldBatchSize'),
      name: 'config.batch_size',
      type: FormFieldType.Number,
      required: false,
      placeholder: '100',
      validation: {
        min: 1,
        message: t('setting.dataSourceValidationMinOne', {
          label: t('setting.dataSourceFieldBatchSize'),
        }),
      },
    },
    {
      label: t('setting.dataSourceFieldUseQueryCache'),
      name: 'config.use_query_cache',
      type: FormFieldType.Switch,
      required: false,
      defaultValue: true,
      horizontal: true,
      valueClassName: 'items-end',
    },
  ],
  [DataSourceKey.REST_API]: [
    // ── Essential fields ──────────────────────────────────────────────
    {
      label: t('setting.dataSourceFieldBaseUrl'),
      name: 'config.url',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'https://api.example.com/v1/resources',
    },
    {
      label: t('setting.dataSourceFieldHttpMethod'),
      name: 'config.method',
      type: FormFieldType.Select,
      required: true,
      options: [
        { label: 'GET', value: 'GET' },
        { label: 'POST', value: 'POST' },
      ],
      defaultValue: 'GET',
    },
    {
      label: t('setting.dataSourceFieldQueryParameters'),
      name: 'config.query_params',
      type: FormFieldType.Textarea,
      required: false,
      placeholder: `key=value\none_per_line=true`,
      tooltip: t('setting.restApiQueryParamsTip'),
    },
    {
      label: t('setting.dataSourceFieldItemsPath'),
      name: 'config.items_path',
      type: FormFieldType.Text,
      required: false,
      placeholder: '$.items',
      tooltip: t('setting.restApiItemsPathTip'),
    },
    {
      label: t('setting.dataSourceFieldIdField'),
      name: 'config.id_field',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'id',
      tooltip: t('setting.restApiIdFieldTip'),
    },
    {
      label: t('setting.dataSourceFieldAuthType'),
      name: 'config.auth_type',
      type: FormFieldType.Select,
      required: true,
      options: [
        {
          label: t('setting.dataSourceOptionNone'),
          value: RestApiAuthType.None,
        },
        {
          label: t('setting.dataSourceOptionApiKeyHeader'),
          value: RestApiAuthType.ApiKeyHeader,
        },
        {
          label: t('setting.dataSourceOptionBearerToken'),
          value: RestApiAuthType.Bearer,
        },
        {
          label: t('setting.dataSourceOptionBasicAuth'),
          value: RestApiAuthType.Basic,
        },
        {
          label: t('setting.dataSourceOptionOAuth2ClientCredentials'),
          value: RestApiAuthType.OAuth2ClientCredentials,
        },
      ],
      defaultValue: RestApiAuthType.None,
    },
    {
      label: t('setting.dataSourceFieldApiKeyHeaderName'),
      name: 'config.auth_config.header_name',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'X-API-Key',
      shouldRender: (values: any) =>
        values?.config?.auth_type === RestApiAuthType.ApiKeyHeader,
      customValidate: (val: string, values: any) => {
        if (
          values?.config?.auth_type === RestApiAuthType.ApiKeyHeader &&
          !(val != null && String(val).trim())
        ) {
          return t('setting.restApiValidationApiKeyHeaderNameRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldApiKeyValue'),
      name: 'config.credentials.api_key',
      type: FormFieldType.Password,
      required: false,
      placeholder: 'API key',
      shouldRender: (values: any) =>
        values?.config?.auth_type === RestApiAuthType.ApiKeyHeader,
      customValidate: (val: string, values: any) => {
        if (
          values?.config?.auth_type === RestApiAuthType.ApiKeyHeader &&
          !val
        ) {
          return t('setting.restApiValidationApiKeyRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldBearerToken'),
      name: 'config.credentials.token',
      type: FormFieldType.Password,
      required: false,
      placeholder: 'Bearer token',
      shouldRender: (values: any) =>
        values?.config?.auth_type === RestApiAuthType.Bearer,
      customValidate: (val: string, values: any) => {
        if (values?.config?.auth_type === RestApiAuthType.Bearer && !val) {
          return t('setting.restApiValidationBearerTokenRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldUsername'),
      name: 'config.credentials.username',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'api-user',
      shouldRender: (values: any) =>
        values?.config?.auth_type === RestApiAuthType.Basic,
      customValidate: (val: string, values: any) => {
        if (
          values?.config?.auth_type === RestApiAuthType.Basic &&
          !(val != null && String(val).trim())
        ) {
          return t('setting.restApiValidationBasicUsernameRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldPassword'),
      name: 'config.credentials.password',
      type: FormFieldType.Password,
      required: false,
      placeholder: 'API password',
      shouldRender: (values: any) =>
        values?.config?.auth_type === RestApiAuthType.Basic,
      customValidate: (val: string, values: any) => {
        if (values?.config?.auth_type === RestApiAuthType.Basic && !val) {
          return t('setting.restApiValidationBasicPasswordRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldTokenUrl'),
      name: 'config.auth_config.token_url',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'https://auth.example.com/oauth/token',
      tooltip: t('setting.restApiTokenUrlTip'),
      shouldRender: (values: any) =>
        values?.config?.auth_type === RestApiAuthType.OAuth2ClientCredentials,
      customValidate: (val: string, values: any) => {
        if (
          values?.config?.auth_type ===
            RestApiAuthType.OAuth2ClientCredentials &&
          !(val != null && String(val).trim())
        ) {
          return t('setting.restApiValidationTokenUrlRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldClientId'),
      name: 'config.credentials.client_id',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'OAuth client ID',
      shouldRender: (values: any) =>
        values?.config?.auth_type === RestApiAuthType.OAuth2ClientCredentials,
      customValidate: (val: string, values: any) => {
        if (
          values?.config?.auth_type ===
            RestApiAuthType.OAuth2ClientCredentials &&
          !(val != null && String(val).trim())
        ) {
          return t('setting.restApiValidationClientIdRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldClientSecret'),
      name: 'config.credentials.client_secret',
      type: FormFieldType.Password,
      required: false,
      placeholder: 'OAuth client secret',
      shouldRender: (values: any) =>
        values?.config?.auth_type === RestApiAuthType.OAuth2ClientCredentials,
      customValidate: (val: string, values: any) => {
        if (
          values?.config?.auth_type ===
            RestApiAuthType.OAuth2ClientCredentials &&
          !val
        ) {
          return t('setting.restApiValidationClientSecretRequired');
        }
        return true;
      },
    },
    {
      label: t('setting.dataSourceFieldScope'),
      name: 'config.auth_config.scope',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'read:items',
      tooltip: t('setting.restApiScopeTip'),
      shouldRender: (values: any) =>
        values?.config?.auth_type === RestApiAuthType.OAuth2ClientCredentials,
    },
    {
      label: t('setting.dataSourceFieldClientAuthMethod'),
      name: 'config.auth_config.client_auth_method',
      type: FormFieldType.Select,
      required: false,
      options: [
        {
          label: t('setting.dataSourceOptionClientAuthBody'),
          value: OAuth2ClientAuthMethod.Body,
        },
        {
          label: t('setting.dataSourceOptionClientAuthBasic'),
          value: OAuth2ClientAuthMethod.Basic,
        },
      ],
      defaultValue: OAuth2ClientAuthMethod.Body,
      shouldRender: (values: any) =>
        values?.config?.auth_type === RestApiAuthType.OAuth2ClientCredentials,
    },
    {
      label: t('setting.dataSourceFieldTokenParams'),
      name: 'config.auth_config.token_params',
      type: FormFieldType.Textarea,
      required: false,
      placeholder: 'audience=https://api.example.com',
      tooltip: t('setting.restApiTokenParamsTip'),
      shouldRender: (values: any) =>
        values?.config?.auth_type === RestApiAuthType.OAuth2ClientCredentials,
    },
    {
      label: t('setting.dataSourceFieldContentFields'),
      name: 'config.content_fields',
      type: FormFieldType.Text,
      required: true,
      placeholder: 'title,body',
      tooltip: t('setting.restApiContentFieldsTip'),
    },
    {
      label: t('setting.dataSourceFieldMetadataFields'),
      name: 'config.metadata_fields',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'author,category',
      tooltip: t('setting.restApiMetadataFieldsTip'),
    },
    {
      label: t('setting.dataSourceFieldPaginationType'),
      name: 'config.pagination_type',
      type: FormFieldType.Select,
      required: true,
      options: [
        { label: t('setting.dataSourceOptionNone'), value: 'none' },
        { label: t('setting.dataSourceOptionPage'), value: 'page' },
        { label: t('setting.dataSourceOptionOffset'), value: 'offset' },
        { label: t('setting.dataSourceOptionCursor'), value: 'cursor' },
      ],
      defaultValue: 'none',
    },
    {
      label: t('setting.dataSourceFieldStartPage'),
      name: 'config.pagination_config.start_page',
      type: FormFieldType.Number,
      required: false,
      defaultValue: 1,
      shouldRender: (values: any) => values?.config?.pagination_type === 'page',
    },
    {
      label: t('setting.dataSourceFieldOffsetParam'),
      name: 'config.pagination_config.offset_param',
      type: FormFieldType.Text,
      required: false,
      defaultValue: 'offset',
      shouldRender: (values: any) =>
        values?.config?.pagination_type === 'offset',
    },
    {
      label: t('setting.dataSourceFieldStartOffset'),
      name: 'config.pagination_config.start_offset',
      type: FormFieldType.Number,
      required: false,
      defaultValue: 0,
      shouldRender: (values: any) =>
        values?.config?.pagination_type === 'offset',
    },
    {
      label: t('setting.dataSourceFieldCursorParam'),
      name: 'config.pagination_config.cursor_param',
      type: FormFieldType.Text,
      required: false,
      defaultValue: 'cursor',
      shouldRender: (values: any) =>
        values?.config?.pagination_type === 'cursor',
    },
    {
      label: t('setting.dataSourceFieldNextCursorJsonpath'),
      name: 'config.pagination_config.next_cursor_path',
      type: FormFieldType.Text,
      required: false,
      placeholder: '$.next_cursor',
      shouldRender: (values: any) =>
        values?.config?.pagination_type === 'cursor',
      tooltip: t('setting.restApiNextCursorPathTip'),
    },
    // ── Advanced settings toggle ──────────────────────────────────────
    {
      label: t('setting.dataSourceFieldAdvancedSettings'),
      name: 'config.show_advanced',
      type: FormFieldType.Switch,
      required: false,
      defaultValue: false,
      horizontal: true,
      valueClassName: 'items-end',
    },
    // ── Advanced fields (hidden until toggled) ────────────────────────
    {
      label: t('setting.dataSourceFieldCustomHeaders'),
      name: 'config.headers',
      type: FormFieldType.Textarea,
      required: false,
      placeholder: `{"X-Custom-Header": "value"}`,
      tooltip: t('setting.restApiHeadersTip'),
      shouldRender: (values: any) => !!values?.config?.show_advanced,
    },
    {
      label: t('setting.dataSourceFieldLimitParam'),
      name: 'config.pagination_config.limit_param',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'limit (leave empty if already in Query Parameters)',
      shouldRender: (values: any) =>
        !!values?.config?.show_advanced &&
        values?.config?.pagination_type === 'offset',
    },
    {
      label: t('setting.dataSourceFieldInitialCursor'),
      name: 'config.pagination_config.initial_cursor',
      type: FormFieldType.Text,
      required: false,
      shouldRender: (values: any) =>
        !!values?.config?.show_advanced &&
        values?.config?.pagination_type === 'cursor',
    },
    {
      label: t('setting.dataSourceFieldMaxPages'),
      name: 'config.max_pages',
      type: FormFieldType.Number,
      required: false,
      defaultValue: 1000,
      shouldRender: (values: any) => !!values?.config?.show_advanced,
    },
    {
      label: t('setting.dataSourceFieldRequestDelay'),
      name: 'config.request_delay',
      type: FormFieldType.Number,
      required: false,
      defaultValue: 0.5,
      placeholder: '0.5',
      tooltip: t('setting.restApiRequestDelayTip'),
      shouldRender: (values: any) => !!values?.config?.show_advanced,
    },
    {
      label: t('setting.dataSourceFieldPollTimestampField'),
      name: 'config.poll_timestamp_field',
      type: FormFieldType.Text,
      required: false,
      placeholder: 'updated_at',
      tooltip: t('setting.restApiPollTimestampFieldTip'),
      shouldRender: (values: any) => !!values?.config?.show_advanced,
    },
    {
      label: t('setting.dataSourceFieldRequestBody'),
      name: 'config.request_body',
      type: FormFieldType.Textarea,
      required: false,
      placeholder: `{"status": "published"}`,
      tooltip: t('setting.restApiRequestBodyTip'),
      shouldRender: (values: any) =>
        !!values?.config?.show_advanced && values?.config?.method === 'POST',
    },
  ],
  ...generateEeDataSourceFormFields(t),
});

export const DataSourceFormDefaultValues = {
  [DataSourceKey.RSS]: {
    name: '',
    source: DataSourceKey.RSS,
    config: {
      feed_url: '',
      batch_size: 2,
    },
  },
  [DataSourceKey.SITEMAP]: {
    name: '',
    source: DataSourceKey.SITEMAP,
    config: {
      sitemap_url: '',
      url_filter: '',
      url_exclude_filter: '',
      follow_pdf_links: false,
      restrict_pdf_to_domain: true,
      user_agent: '',
      batch_size: 10,
    },
  },
  [DataSourceKey.S3]: {
    name: '',
    source: DataSourceKey.S3,
    config: {
      bucket_name: '',
      bucket_type: 's3',
      prefix: '',
      credentials: {
        aws_access_key_id: '',
        aws_secret_access_key: '',
        region: '',
        authentication_method: 'access_key',
        aws_role_arn: '',
        endpoint_url: '',
        addressing_style: 'virtual',
      },
    },
  },
  [DataSourceKey.R2]: {
    name: '',
    source: DataSourceKey.R2,
    config: {
      bucket_name: '',
      credentials: {
        account_id: '',
        r2_access_key_id: '',
        r2_secret_access_key: '',
      },
    },
  },
  [DataSourceKey.NOTION]: {
    name: '',
    source: DataSourceKey.NOTION,
    config: {
      root_page_id: '',
      credentials: {
        notion_integration_token: '',
      },
    },
  },
  [DataSourceKey.DISCORD]: {
    name: '',
    source: DataSourceKey.DISCORD,
    config: {
      server_ids: [],
      channels: [],
      credentials: {
        discord_bot_token: '',
      },
    },
  },
  [DataSourceKey.TENSORUST]: {
    name: '',
    source: DataSourceKey.TENSORUST,
    config: {
      product: 'linkedin-jobs',
      query: '',
      location: '',
      browser_link: false,
    },
  },
  [DataSourceKey.XQUIK]: {
    name: '',
    source: DataSourceKey.XQUIK,
    config: {
      query: '',
      query_type: 'Latest',
      page_size: 100,
      max_pages: 10,
      batch_size: 32,
      request_delay: 0.5,
      credentials: {
        xquik_api_key: '',
      },
    },
  },
  [DataSourceKey.CONFLUENCE]: {
    name: '',
    source: DataSourceKey.CONFLUENCE,
    config: {
      wiki_base: '',
      is_cloud: true,
      space: '',
      page_id: '',
      credentials: {
        confluence_username: '',
        confluence_access_token: '',
      },
      index_mode: 'everything',
    },
  },
  [DataSourceKey.GOOGLE_DRIVE]: {
    name: '',
    source: DataSourceKey.GOOGLE_DRIVE,
    config: {
      include_shared_drives: false,
      include_my_drives: true,
      include_files_shared_with_me: false,
      allow_images: false,
      shared_drive_urls: '',
      shared_folder_urls: '',
      my_drive_emails: '',
      specific_user_emails: '',
      credentials: {
        google_primary_admin: '',
        google_tokens: '',
        authentication_method: 'uploaded',
      },
    },
  },
  [DataSourceKey.GMAIL]: {
    name: '',
    source: DataSourceKey.GMAIL,
    config: {
      credentials: {
        google_primary_admin: '',
        google_tokens: '',
        authentication_method: 'uploaded',
      },
    },
  },
  [DataSourceKey.GOOGLE_CLOUD_STORAGE]: {
    name: '',
    source: DataSourceKey.GOOGLE_CLOUD_STORAGE,
    config: {
      bucket_name: '',
      credentials: {
        access_key_id: '',
        secret_access_key: '',
      },
    },
  },
  [DataSourceKey.OCI_STORAGE]: {
    name: '',
    source: DataSourceKey.OCI_STORAGE,
    config: {
      bucket_name: '',
      credentials: {
        namespace: '',
        region: '',
        access_key_id: '',
        secret_access_key: '',
      },
    },
  },
  [DataSourceKey.MOODLE]: {
    name: '',
    source: DataSourceKey.MOODLE,
    config: {
      moodle_url: '',
      credentials: {
        moodle_token: '',
      },
    },
  },
  [DataSourceKey.TEAMS]: {
    name: '',
    source: DataSourceKey.TEAMS,
    config: {
      credentials: {
        tenant_id: '',
        client_id: '',
        client_secret: '',
      },
    },
  },
  [DataSourceKey.SLACK]: {
    name: '',
    source: DataSourceKey.SLACK,
    config: {
      channels: [],
      credentials: {
        slack_bot_token: '',
      },
    },
  },
  [DataSourceKey.SHAREPOINT]: {
    name: '',
    source: DataSourceKey.SHAREPOINT,
    config: {
      credentials: {
        site_url: '',
        tenant_id: '',
        client_id: '',
        client_secret: '',
      },
    },
  },
  [DataSourceKey.JIRA]: {
    name: '',
    source: DataSourceKey.JIRA,
    config: {
      is_cloud: true,
      base_url: '',
      project_key: '',
      jql_query: '',
      batch_size: 2,
      include_comments: true,
      include_attachments: false,
      attachment_size_limit: 10 * 1024 * 1024,
      labels_to_skip: [],
      comment_email_blacklist: [],
      scoped_token: false,
      credentials: {
        jira_user_email: '',
        jira_username: '',
        jira_api_token: '',
        jira_password: '',
      },
    },
  },
  [DataSourceKey.WEBDAV]: {
    name: '',
    source: DataSourceKey.WEBDAV,
    config: {
      base_url: '',
      remote_path: '/',
      credentials: {
        username: '',
        password: '',
      },
    },
  },
  [DataSourceKey.DROPBOX]: {
    name: '',
    source: DataSourceKey.DROPBOX,
    config: {
      batch_size: 2,
      credentials: {
        dropbox_access_token: '',
      },
    },
  },
  [DataSourceKey.BOX]: {
    name: '',
    source: DataSourceKey.BOX,
    config: {
      name: '',
      folder_id: '0',
      credentials: {
        box_tokens: '',
      },
    },
  },
  [DataSourceKey.AIRTABLE]: {
    name: '',
    source: DataSourceKey.AIRTABLE,
    config: {
      name: '',
      base_id: '',
      table_name_or_id: '',
      credentials: {
        airtable_access_token: '',
      },
    },
  },
  [DataSourceKey.GITLAB]: {
    name: '',
    source: DataSourceKey.GITLAB,
    config: {
      project_owner: '',
      project_name: '',
      gitlab_url: 'https://gitlab.com',
      include_mrs: true,
      include_issues: true,
      include_code_files: true,
      credentials: {
        gitlab_access_token: '',
      },
    },
  },
  [DataSourceKey.ASANA]: {
    name: '',
    source: DataSourceKey.ASANA,
    config: {
      name: '',
      asana_workspace_id: '',
      asana_project_ids: '',
      asana_team_id: '',
      credentials: {
        asana_api_token_secret: '',
      },
    },
  },
  [DataSourceKey.TASKADE]: {
    name: '',
    source: DataSourceKey.TASKADE,
    config: {
      workspace_ids: '',
      include_notes: true,
      credentials: {
        taskade_api_token: '',
      },
    },
  },
  [DataSourceKey.GITHUB]: {
    name: '',
    source: DataSourceKey.GITHUB,
    config: {
      repository_owner: '',
      repository_name: '',
      include_pull_requests: true,
      include_issues: true,
      credentials: {
        github_access_token: '',
      },
    },
  },
  [DataSourceKey.IMAP]: {
    name: '',
    source: DataSourceKey.IMAP,
    config: {
      name: '',
      imap_host: '',
      imap_port: 993,
      imap_mailbox: [],
      poll_range: 30,
      credentials: {
        imap_username: '',
        imap_password: '',
      },
    },
  },
  [DataSourceKey.AZURE_DEVOPS]: {
    name: '',
    source: DataSourceKey.AZURE_DEVOPS,
    config: {
      base_url: '',
      organization: '',
      index_mode: 'organization',
      projects: '',
      repositories: '',
      content_types: 'both',
      credentials: {
        azure_devops_pat: '',
      },
    },
  },
  [DataSourceKey.BITBUCKET]: {
    name: '',
    source: DataSourceKey.BITBUCKET,
    config: {
      workspace: '',
      index_mode: 'workspace',
      repository_slugs: '',
      projects: '',
    },
    credentials: {
      bitbucket_api_token: '',
    },
  },
  [DataSourceKey.ZENDESK]: {
    name: '',
    source: DataSourceKey.ZENDESK,
    config: {
      name: '',
      zendesk_content_type: 'articles',
      credentials: {
        zendesk_subdomain: '',
        zendesk_email: '',
        zendesk_token: '',
      },
    },
  },
  [DataSourceKey.MAYDAY]: {
    name: '',
    source: DataSourceKey.MAYDAY,
    config: {
      base_url: '',
      token_url: '',
      collections: '',
      languages: '',
      credentials: {
        client_id: '',
        client_secret: '',
      },
    },
  },
  [DataSourceKey.ZOTERO]: {
    name: '',
    source: DataSourceKey.ZOTERO,
    config: {
      zotero_user_id: '',
      storage_mode: 'zotero_storage',
      webdav_url: '',
      batch_size: 4,
      credentials: {
        zotero_api_key: '',
        webdav_username: '',
        webdav_password: '',
      },
    },
  },
  [DataSourceKey.SEAFILE]: {
    name: '',
    source: DataSourceKey.SEAFILE,
    config: {
      seafile_url: '',
      sync_scope: 'account',
      repo_id: '',
      sync_path: '',
      include_shared: true,
      batch_size: 100,
      credentials: {
        seafile_token: '',
        repo_token: '',
      },
    },
  },
  [DataSourceKey.MYSQL]: {
    name: '',
    source: DataSourceKey.MYSQL,
    config: {
      host: 'localhost',
      port: 3306,
      database: '',
      query: '',
      content_columns: '',
      metadata_columns: '',
      id_column: '',
      timestamp_column: '',
      batch_size: 32,
      credentials: {
        username: '',
        password: '',
      },
    },
  },
  [DataSourceKey.POSTGRESQL]: {
    name: '',
    source: DataSourceKey.POSTGRESQL,
    config: {
      host: 'localhost',
      port: 5432,
      database: '',
      query: '',
      content_columns: '',
      metadata_columns: '',
      id_column: '',
      timestamp_column: '',
      batch_size: 32,
      credentials: {
        username: '',
        password: '',
      },
    },
  },
  [DataSourceKey.BIGQUERY]: {
    name: '',
    source: DataSourceKey.BIGQUERY,
    config: {
      project_id: '',
      dataset_id: '',
      table_id: '',
      location: '',
      query: '',
      content_columns: '',
      metadata_columns: '',
      id_column: '',
      timestamp_column: '',
      batch_size: 100,
      page_size: 1000,
      maximum_bytes_billed: 1073741824,
      job_timeout_ms: 300000,
      use_query_cache: true,
      credentials: {
        service_account_json: '',
      },
    },
  },
  [DataSourceKey.ONEDRIVE]: {
    name: '',
    source: DataSourceKey.ONEDRIVE,
    config: {
      folder_path: '',
      batch_size: 2,
      credentials: {
        tenant_id: '',
        client_id: '',
        client_secret: '',
      },
    },
  },
  [DataSourceKey.OUTLOOK]: {
    name: '',
    source: DataSourceKey.OUTLOOK,
    config: {
      folder: 'inbox',
      user_ids: '',
      batch_size: 2,
      credentials: {
        tenant_id: '',
        client_id: '',
        client_secret: '',
      },
    },
  },
  [DataSourceKey.SALESFORCE]: {
    name: '',
    source: DataSourceKey.SALESFORCE,
    config: {
      objects: '',
      api_version: 'v59.0',
      batch_size: 2,
      credentials: {
        instance_url: '',
        client_id: '',
        client_secret: '',
      },
    },
  },
  [DataSourceKey.AZURE_BLOB]: {
    name: '',
    source: DataSourceKey.AZURE_BLOB,
    config: {
      auth_mode: 'account_key',
      prefix: '',
      batch_size: 2,
      credentials: {
        account_name: '',
        account_key: '',
        connection_string: '',
        container_url: '',
        sas_token: '',
        container_name: '',
      },
    },
  },
  [DataSourceKey.REST_API]: {
    name: '',
    source: DataSourceKey.REST_API,
    config: {
      url: '',
      method: 'GET',
      query_params: '',
      headers: '',
      auth_type: RestApiAuthType.None,
      auth_config: {
        token_url: '',
        client_auth_method: OAuth2ClientAuthMethod.Body,
      },
      items_path: '',
      id_field: '',
      content_fields: '',
      metadata_fields: '',
      pagination_type: 'none',
      pagination_config: {},
      poll_timestamp_field: '',
      request_body: '',
      max_pages: 1000,
      request_delay: 0.5,
      show_advanced: false,
      credentials: {
        api_key: '',
        token: '',
        username: '',
        password: '',
        client_id: '',
        client_secret: '',
      },
    },
  },
  ...eeDataSourceDefaultValues,
};

export const getDataSourceFieldsWithExtras = (
  t: TFunction,
  source?: DataSourceKey,
) => {
  if (!source) {
    return [];
  }

  const formFields = generateDataSourceFormFields(t);
  const sourceFields = formFields[source] || [];
  const extraFields = getCommonExtraFields(t, source);

  if (source !== DataSourceKey.JIRA) {
    return [...sourceFields, ...extraFields];
  }

  const modeFieldIndex = sourceFields.findIndex(
    (field) => field.name === 'config.is_cloud',
  );
  if (modeFieldIndex < 0) {
    return [...sourceFields, ...extraFields];
  }

  const sharedFields = sourceFields.slice(0, modeFieldIndex);
  const modeFields = sourceFields.slice(modeFieldIndex);

  return [...sharedFields, ...extraFields, ...modeFields];
};
