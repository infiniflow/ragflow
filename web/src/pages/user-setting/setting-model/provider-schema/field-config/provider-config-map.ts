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

import { FormFieldType } from '@/components/dynamic-form';
import { LLMFactory } from '@/constants/llm';
import type { ProviderConfig } from '../types';
import { parseApiKeyAsObject } from './utils';

const buildAzureApiKey = (values: Record<string, any>) =>
  values.api_version
    ? { api_key: values.api_key ?? '', api_version: values.api_version }
    : (values.api_key ?? '');

const buildMineruApiKey = (values: Record<string, any>) => {
  const cfg: Record<string, any> = { ...values };
  delete cfg.instance_name;
  cfg.mineru_delete_output = values.mineru_delete_output ? '1' : '0';
  if (
    values.mineru_backend !== 'vlm-http-client' &&
    values.mineru_backend !== 'hybrid-http-client'
  ) {
    delete cfg.mineru_server_url;
  }
  return cfg;
};

export const SCALEWAY_BASE_URL_TEMPLATE =
  'https://api.scaleway.ai/<project_id>/v1';

// Vertex AI locations serving Gemini models. "global" serves most models,
// including ones not yet released regionally; "eu" and "us" are
// multi-regions for data residency. Model availability varies by location,
// and any other valid location ID can be typed in.
const GOOGLE_CLOUD_DEFAULT_REGION = 'global';
const GOOGLE_CLOUD_REGION_OPTIONS = [
  { label: 'global (recommended, most models)', value: 'global' },
  { label: 'us (United States multi-region)', value: 'us' },
  { label: 'eu (European Union multi-region)', value: 'eu' },
  { label: 'us-central1 (Iowa)', value: 'us-central1' },
  { label: 'us-east1 (South Carolina)', value: 'us-east1' },
  { label: 'us-east4 (Northern Virginia)', value: 'us-east4' },
  { label: 'us-east5 (Columbus)', value: 'us-east5' },
  { label: 'us-south1 (Dallas)', value: 'us-south1' },
  { label: 'us-west1 (Oregon)', value: 'us-west1' },
  { label: 'us-west4 (Las Vegas)', value: 'us-west4' },
  {
    label: 'northamerica-northeast1 (Montréal)',
    value: 'northamerica-northeast1',
  },
  { label: 'southamerica-east1 (São Paulo)', value: 'southamerica-east1' },
  { label: 'europe-west1 (Belgium)', value: 'europe-west1' },
  { label: 'europe-west2 (London)', value: 'europe-west2' },
  { label: 'europe-west3 (Frankfurt)', value: 'europe-west3' },
  { label: 'europe-west4 (Netherlands)', value: 'europe-west4' },
  { label: 'europe-west6 (Zürich)', value: 'europe-west6' },
  { label: 'europe-west8 (Milan)', value: 'europe-west8' },
  { label: 'europe-west9 (Paris)', value: 'europe-west9' },
  { label: 'europe-north1 (Finland)', value: 'europe-north1' },
  { label: 'europe-central2 (Warsaw)', value: 'europe-central2' },
  { label: 'europe-southwest1 (Madrid)', value: 'europe-southwest1' },
  { label: 'me-central1 (Doha)', value: 'me-central1' },
  { label: 'me-central2 (Dammam)', value: 'me-central2' },
  { label: 'me-west1 (Tel Aviv)', value: 'me-west1' },
  { label: 'asia-east1 (Taiwan)', value: 'asia-east1' },
  { label: 'asia-east2 (Hong Kong)', value: 'asia-east2' },
  { label: 'asia-northeast1 (Tokyo)', value: 'asia-northeast1' },
  { label: 'asia-northeast3 (Seoul)', value: 'asia-northeast3' },
  { label: 'asia-south1 (Mumbai)', value: 'asia-south1' },
  { label: 'asia-southeast1 (Singapore)', value: 'asia-southeast1' },
  { label: 'australia-southeast1 (Sydney)', value: 'australia-southeast1' },
];

/**
 * Factory configuration mapping table
 * key: LLMFactory value
 * value: ProviderConfig
 */
export const ProviderConfigMap: Record<string, ProviderConfig> = {
  // ============ Azure OpenAI ============
  [LLMFactory.AzureOpenAI]: {
    llmFactory: LLMFactory.AzureOpenAI,
    title: 'Azure OpenAI',
    fields: [
      {
        name: 'instance_name',
        label: 'instanceName',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'instanceNameMessage',
        tooltip: 'instanceNameTip',
        validation: { message: 'instanceNameMessage' },
      },
      {
        name: 'api_key',
        label: 'apiKey',
        type: FormFieldType.Password,
        required: false,
        placeholder: 'apiKeyMessage',
        shouldRender: 'hideWhenInstanceExists',
        validation: { message: 'apiKeyMessage' },
      },
      {
        name: 'base_url',
        label: 'addLlmBaseUrl',
        type: 'inputSelect',
        required: true,
        placeholder: 'baseUrlNameMessage',
        shouldRender: 'hideWhenInstanceExists',
        validation: { message: 'baseUrlNameMessage' },
      },
      {
        name: 'api_version',
        label: 'apiVersion',
        type: FormFieldType.Text,
        required: false,
        placeholder: 'apiVersionMessage',
        defaultValue: '2024-10-21',
      },
    ],
    verifyTransform: (values) => ({
      apiKey: buildAzureApiKey(values),
      baseUrl: values.base_url,
      modelInfo: [],
    }),
    submitTransform: (values) => {
      const apiKey = buildAzureApiKey(values);
      return {
        instance_name: values.instance_name,
        llm_factory: LLMFactory.AzureOpenAI,
        base_url: values.base_url,
        api_key: apiKey,
        model_info: [],
      };
    },
  },

  // ============ Scaleway ============
  [LLMFactory.Scaleway]: {
    llmFactory: LLMFactory.Scaleway,
    title: 'Scaleway',
    fields: [
      {
        name: 'instance_name',
        label: 'instanceName',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'instanceNameMessage',
        tooltip: 'instanceNameTip',
        autoComplete: 'new-password',
        validation: { message: 'instanceNameMessage' },
      },
      {
        name: 'api_key',
        label: 'apiKey',
        type: FormFieldType.Password,
        required: true,
        placeholder: 'apiKeyMessage',
        autoComplete: 'new-password',
        validation: { message: 'apiKeyMessage' },
      },
      {
        name: 'base_url',
        label: 'baseUrl',
        type: FormFieldType.Text,
        required: true,
        // Pre-filled template: users replace <project_id> with their Scaleway
        // Project ID, or enter the URL of a dedicated deployment.
        defaultValue: SCALEWAY_BASE_URL_TEMPLATE,
        placeholder: 'scalewayBaseUrlPlaceholder',
        tooltip: 'scalewayBaseUrlTip',
        validation: { message: 'baseUrlNameMessage' },
      },
    ],
    verifyTransform: (values) => ({
      apiKey: values.api_key,
      baseUrl: String(values.base_url ?? '').trim(),
    }),
    submitTransform: (values) => ({
      instance_name: values.instance_name,
      llm_factory: LLMFactory.Scaleway,
      api_key: values.api_key ?? '',
      base_url: String(values.base_url ?? '').trim(),
      model_info: [],
    }),
  },

  // ============ VolcEngine ============
  [LLMFactory.VolcEngine]: {
    llmFactory: LLMFactory.VolcEngine,
    title: 'VolcEngine',
    docLink: 'https://www.volcengine.com/docs/82379/1302008',
    docLinkI18nKey: 'ollamaLink',
    fields: [
      {
        name: 'instance_name',
        label: 'instanceName',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'instanceNameMessage',
        tooltip: 'instanceNameTip',
        validation: { message: 'instanceNameMessage' },
      },
      {
        name: 'api_key',
        label: 'addArkApiKey',
        type: FormFieldType.Password,
        required: true,
        placeholder: 'ArkApiKeyMessage',
        shouldRender: 'hideWhenInstanceExists',
        validation: { message: 'ArkApiKeyMessage' },
      },
    ],
    verifyTransform: (values) => ({
      apiKey: values.api_key,
      modelInfo: [],
    }),
    submitTransform: (values) => ({
      instance_name: values.instance_name,
      llm_factory: LLMFactory.VolcEngine,
      api_key: values.api_key,
      model_info: [],
    }),
  },

  // ============ Google Cloud ============
  [LLMFactory.GoogleCloud]: {
    llmFactory: LLMFactory.GoogleCloud,
    title: 'Google Cloud',
    fields: [
      {
        name: 'instance_name',
        label: 'instanceName',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'instanceNameMessage',
        tooltip: 'instanceNameTip',
        validation: { message: 'instanceNameMessage' },
      },
      {
        name: 'google_project_id',
        label: 'addGoogleProjectID',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'GoogleProjectIDMessage',
        shouldRender: 'hideWhenInstanceExists',
        validation: { message: 'GoogleProjectIDMessage' },
      },
      {
        name: 'google_region',
        label: 'addGoogleRegion',
        type: 'inputSelect',
        required: true,
        placeholder: 'GoogleRegionMessage',
        tooltip: 'GoogleRegionTip',
        defaultValue: GOOGLE_CLOUD_DEFAULT_REGION,
        options: GOOGLE_CLOUD_REGION_OPTIONS,
        shouldRender: 'hideWhenInstanceExists',
        validation: { message: 'GoogleRegionMessage' },
      },
      {
        name: 'google_service_account_key',
        label: 'addGoogleServiceAccountKey',
        type: FormFieldType.Password,
        required: true,
        placeholder: 'GoogleServiceAccountKeyMessage',
        shouldRender: 'hideWhenInstanceExists',
        validation: { message: 'GoogleServiceAccountKeyMessage' },
      },
    ],
    verifyTransform: (values) => ({
      apiKey: {
        google_project_id: values.google_project_id,
        google_region: values.google_region,
        google_service_account_key: values.google_service_account_key,
      },
      modelInfo: [],
    }),
    submitTransform: (values) => ({
      instance_name: values.instance_name,
      llm_factory: LLMFactory.GoogleCloud,
      api_key: {
        google_project_id: values.google_project_id,
        google_region: values.google_region,
        google_service_account_key: values.google_service_account_key,
      },
      model_info: [],
    }),
    echoTransform: (instance) => ({
      google_project_id: instance.google_project_id ?? '',
      google_region: instance.google_region || GOOGLE_CLOUD_DEFAULT_REGION,
      google_service_account_key: instance.google_service_account_key ?? '',
    }),
  },

  // ============ Tencent Cloud ============
  [LLMFactory.TencentCloud]: {
    llmFactory: LLMFactory.TencentCloud,
    title: 'Tencent Cloud',
    docLink: 'https://cloud.tencent.com/document/api/1093/37823',
    docLinkI18nKey: 'TencentCloudLink',
    fields: [
      {
        name: 'instance_name',
        label: 'instanceName',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'instanceNameMessage',
        tooltip: 'instanceNameTip',
        validation: { message: 'instanceNameMessage' },
      },
      {
        name: 'TencentCloud_sid',
        label: 'addTencentCloudSID',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'TencentCloudSIDMessage',
        shouldRender: 'hideWhenInstanceExists',
        validation: { message: 'TencentCloudSIDMessage' },
      },
      {
        name: 'TencentCloud_sk',
        label: 'addTencentCloudSK',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'TencentCloudSKMessage',
        shouldRender: 'hideWhenInstanceExists',
        validation: { message: 'TencentCloudSKMessage' },
      },
    ],
    verifyTransform: (values) => ({
      apiKey: {
        TencentCloud_sid: values.TencentCloud_sid,
        TencentCloud_sk: values.TencentCloud_sk,
      },
      modelInfo: [],
    }),
    submitTransform: (values) => ({
      instance_name: values.instance_name,
      llm_factory: LLMFactory.TencentCloud,
      api_key: {
        TencentCloud_sid: values.TencentCloud_sid,
        TencentCloud_sk: values.TencentCloud_sk,
      },
      model_info: [],
    }),
    echoTransform: (instance) => ({
      TencentCloud_sid: instance.TencentCloud_sid ?? '',
      TencentCloud_sk: instance.TencentCloud_sk ?? '',
    }),
  },

  // ============ XunFei Spark ============
  // [LLMFactory.XunFeiSpark]: {
  //   llmFactory: LLMFactory.XunFeiSpark,
  //   title: 'XunFei Spark',
  //   fields: [
  //     {
  //       name: 'instance_name',
  //       label: 'instanceName',
  //       type: FormFieldType.Text,
  //       required: true,
  //       placeholder: 'instanceNameMessage',
  //       tooltip: 'instanceNameTip',
  //       validation: { message: 'instanceNameMessage' },
  //     },
  //     {
  //       name: 'spark_api_password',
  //       label: 'addSparkAPIPassword',
  //       type: FormFieldType.Password,
  //       required: true,
  //       placeholder: 'SparkAPIPasswordMessage',
  //       shouldRender: 'hideWhenInstanceExists',
  //       validation: { message: 'SparkAPIPasswordMessage' },
  //     },
  //     {
  //       name: 'spark_app_id',
  //       label: 'addSparkAPPID',
  //       type: FormFieldType.Text,
  //       required: true,
  //       placeholder: 'SparkAPPIDMessage',
  //       shouldRender: 'hideWhenInstanceExists',
  //       validation: { message: 'SparkAPPIDMessage' },
  //     },
  //     {
  //       name: 'spark_api_secret',
  //       label: 'addSparkAPISecret',
  //       type: FormFieldType.Text,
  //       required: true,
  //       placeholder: 'SparkAPISecretMessage',
  //       shouldRender: 'hideWhenInstanceExists',
  //       validation: { message: 'SparkAPISecretMessage' },
  //     },
  //     {
  //       name: 'spark_api_key',
  //       label: 'addSparkAPIKey',
  //       type: FormFieldType.Text,
  //       required: true,
  //       placeholder: 'SparkAPIKeyMessage',
  //       shouldRender: 'hideWhenInstanceExists',
  //       validation: { message: 'SparkAPIKeyMessage' },
  //     },
  //   ],
  //   verifyTransform: (values) => ({
  //     apiKey: {
  //       spark_api_password: values.spark_api_password,
  //       spark_app_id: values.spark_app_id,
  //       spark_api_secret: values.spark_api_secret,
  //       spark_api_key: values.spark_api_key,
  //     },
  //     modelInfo: [],
  //   }),
  //   submitTransform: (values) => ({
  //     instance_name: values.instance_name,
  //     llm_factory: LLMFactory.XunFeiSpark,
  //     api_key: {
  //       spark_api_password: values.spark_api_password,
  //       spark_app_id: values.spark_app_id,
  //       spark_api_secret: values.spark_api_secret,
  //       spark_api_key: values.spark_api_key,
  //     },
  //     model_info: [],
  //   }),
  //   echoTransform: (instance) => {
  //     const obj = parseApiKeyAsObject(instance.api_key) ?? {};
  //     return {
  //       spark_api_password: obj.spark_api_password ?? '',
  //       spark_app_id: obj.spark_app_id ?? '',
  //       spark_api_secret: obj.spark_api_secret ?? '',
  //       spark_api_key: obj.spark_api_key ?? '',
  //     };
  //   },
  // },

  // ============ Baidu YiYan ============
  [LLMFactory.BaiduYiYan]: {
    llmFactory: LLMFactory.BaiduYiYan,
    title: 'Baidu YiYan',
    fields: [
      {
        name: 'instance_name',
        label: 'instanceName',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'instanceNameMessage',
        tooltip: 'instanceNameTip',
        validation: { message: 'instanceNameMessage' },
      },
      {
        name: 'api_key',
        label: 'apiKey',
        type: FormFieldType.Password,
        required: true,
        placeholder: 'apiKeyMessage',
        shouldRender: 'hideWhenInstanceExists',
        validation: { message: 'apiKeyMessage' },
      },
      {
        name: 'base_url',
        label: 'addLlmBaseUrl',
        type: 'inputSelect',
        required: false,
        placeholder: 'baseUrlNameMessage',
        shouldRender: 'hideWhenInstanceExists',
        validation: { message: 'baseUrlNameMessage' },
      },
    ],
    verifyTransform: (values) => ({
      apiKey: values.api_key,
      baseUrl: values.base_url,
      modelInfo: [],
    }),
    submitTransform: (values) => ({
      instance_name: values.instance_name,
      llm_factory: LLMFactory.BaiduYiYan,
      api_key: values.api_key,
      base_url: values.base_url,
      model_info: [],
    }),
  },

  // ============ Fish Audio ============
  [LLMFactory.FishAudio]: {
    llmFactory: LLMFactory.FishAudio,
    title: 'Fish Audio',
    docLink: 'https://fish.audio',
    docLinkI18nKey: 'FishAudioLink',
    fields: [
      {
        name: 'instance_name',
        label: 'instanceName',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'instanceNameMessage',
        tooltip: 'instanceNameTip',
        validation: { message: 'instanceNameMessage' },
      },
      {
        name: 'fish_audio_ak',
        label: 'addFishAudioAK',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'FishAudioAKMessage',
        shouldRender: 'hideWhenInstanceExists',
        validation: { message: 'FishAudioAKMessage' },
      },
      {
        name: 'fish_audio_refid',
        label: 'addFishAudioRefID',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'FishAudioRefIDMessage',
        shouldRender: 'hideWhenInstanceExists',
        validation: { message: 'FishAudioRefIDMessage' },
      },
    ],
    verifyTransform: (values) => ({
      apiKey: {
        fish_audio_ak: values.fish_audio_ak,
        fish_audio_refid: values.fish_audio_refid,
      },
      modelInfo: [],
    }),
    submitTransform: (values) => ({
      instance_name: values.instance_name,
      llm_factory: LLMFactory.FishAudio,
      api_key: {
        fish_audio_ak: values.fish_audio_ak,
        fish_audio_refid: values.fish_audio_refid,
      },
      model_info: [],
    }),
    echoTransform: (instance) => ({
      fish_audio_ak: instance.fish_audio_ak ?? '',
      fish_audio_refid: instance.fish_audio_refid ?? '',
    }),
  },

  // ============ OpenDataLoader ============
  [LLMFactory.OpenDataLoader]: {
    llmFactory: LLMFactory.OpenDataLoader,
    title: 'OpenDataLoader',
    fields: [
      {
        name: 'instance_name',
        label: 'instanceName',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'instanceNameMessage',
        tooltip: 'instanceNameTip',
        validation: { message: 'instanceNameMessage' },
      },
      {
        name: 'opendataloader_api_key',
        label: 'apiKey',
        type: FormFieldType.Password,
        required: false,
        placeholder: 'apiKeyPlaceholder',
      },
      {
        name: 'opendataloader_apiserver',
        label: 'baseUrl',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'opendataloaderApiserverPlaceholder',
        validation: { message: 'opendataloaderApiserverMessage' },
      },
    ],
    verifyTransform: (values) => {
      const cfg: Record<string, any> = {};
      if (values.opendataloader_apiserver) {
        cfg.opendataloader_apiserver = values.opendataloader_apiserver;
      }
      if (values.opendataloader_api_key) {
        cfg.opendataloader_api_key = values.opendataloader_api_key;
      }
      return {
        apiKey: cfg,
        baseUrl: values.opendataloader_apiserver,
        modelInfo: [],
      };
    },
    submitTransform: (values) => {
      const cfg: Record<string, any> = {};
      if (values.opendataloader_apiserver) {
        cfg.opendataloader_apiserver = values.opendataloader_apiserver;
      }
      if (values.opendataloader_api_key) {
        cfg.opendataloader_api_key = values.opendataloader_api_key;
      }
      return {
        instance_name: values.instance_name,
        llm_factory: LLMFactory.OpenDataLoader,
        api_key: cfg,
        base_url: '',
        model_info: [],
      };
    },
    echoTransform: (instance) => {
      const obj = parseApiKeyAsObject(instance.api_key_config) ?? {};
      return {
        opendataloader_apiserver: obj.opendataloader_apiserver ?? '',
        opendataloader_api_key: obj.opendataloader_api_key ?? '',
      };
    },
  },

  // ============ PaddleOCR ============
  [LLMFactory.PaddleOCR]: {
    llmFactory: LLMFactory.PaddleOCR,
    title: 'PaddleOCR',
    fields: [
      {
        name: 'instance_name',
        label: 'instanceName',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'instanceNameMessage',
        tooltip: 'instanceNameTip',
        validation: { message: 'instanceNameMessage' },
      },
      {
        name: 'paddleocr_access_token',
        label: 'paddleocrAccessToken',
        type: FormFieldType.Password,
        required: false,
        placeholder: 'paddleocrAccessTokenPlaceholder',
        autoComplete: 'new-password',
        validation: { message: 'paddleocrAccessTokenMessage' },
      },
      {
        name: 'paddleocr_api_url',
        label: 'paddleocrApiUrl',
        type: 'inputSelect',
        required: true,
        placeholder: 'paddleocrApiUrlPlaceholder',
        autoComplete: 'new-password',
        validation: { message: 'paddleocrApiUrlMessage' },
      },
    ],
    verifyTransform: (values) => {
      const cfg: Record<string, any> = {};
      if (values.paddleocr_api_url)
        cfg.paddleocr_api_url = values.paddleocr_api_url;
      if (values.paddleocr_access_token)
        cfg.paddleocr_access_token = values.paddleocr_access_token;
      return {
        apiKey: cfg,
        baseUrl: values.paddleocr_api_url,
        modelInfo: [],
      };
    },
    submitTransform: (values) => {
      const cfg: Record<string, any> = {};
      if (values.paddleocr_api_url)
        cfg.paddleocr_api_url = values.paddleocr_api_url;
      if (values.paddleocr_access_token)
        cfg.paddleocr_access_token = values.paddleocr_access_token;
      return {
        instance_name: values.instance_name,
        llm_factory: LLMFactory.PaddleOCR,
        api_key: cfg,
        base_url: '',
        model_info: [],
      };
    },
    echoTransform: (instance) => {
      const obj = parseApiKeyAsObject(instance.api_key_config) ?? {};
      return {
        paddleocr_api_url: obj.paddleocr_api_url ?? '',
        paddleocr_access_token: obj.paddleocr_access_token ?? '',
      };
    },
  },

  // ============ PaddleOCR.local ============
  [LLMFactory.PaddleOCRLocal]: {
    llmFactory: LLMFactory.PaddleOCRLocal,
    title: 'PaddleOCR.local',
    fields: [
      {
        name: 'instance_name',
        label: 'instanceName',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'instanceNameMessage',
        tooltip: 'instanceNameTip',
        validation: { message: 'instanceNameMessage' },
      },
      {
        name: 'paddleocr_access_token',
        label: 'paddleocrAccessToken',
        type: FormFieldType.Password,
        required: false,
        placeholder: 'paddleocrAccessTokenPlaceholder',
        autoComplete: 'new-password',
        validation: { message: 'paddleocrAccessTokenMessage' },
      },
      {
        name: 'paddleocr_api_url',
        label: 'paddleocrApiUrl',
        type: 'inputSelect',
        required: true,
        placeholder: 'paddleocrApiUrlPlaceholder',
        autoComplete: 'new-password',
        validation: { message: 'paddleocrApiUrlMessage' },
      },
    ],
    verifyTransform: (values) => ({
      apiKey: values.paddleocr_access_token ?? '',
      baseUrl: values.paddleocr_api_url,
      modelInfo: [],
    }),
    submitTransform: (values) => ({
      instance_name: values.instance_name,
      llm_factory: LLMFactory.PaddleOCRLocal,
      api_key: values.paddleocr_access_token ?? '',
      base_url: values.paddleocr_api_url,
      model_info: [],
    }),
    echoTransform: (instance) => ({
      paddleocr_api_url: instance.base_url ?? '',
      paddleocr_access_token: '',
    }),
  },

  // ============ MinerU ============
  [LLMFactory.MinerU]: {
    llmFactory: LLMFactory.MinerU,
    title: 'MinerU',
    fields: [
      {
        name: 'instance_name',
        label: 'instanceName',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'instanceNameMessage',
        tooltip: 'instanceNameTip',
        validation: { message: 'instanceNameMessage' },
      },
      {
        name: 'mineru_apiserver',
        label: 'mineruApiserver',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'mineruApiserverPlaceholder',
        validation: { message: 'mineruApiserverMessage' },
      },
      {
        name: 'mineru_api_token',
        label: 'mineruApiToken',
        type: FormFieldType.Password,
        required: false,
        placeholder: 'mineruApiTokenPlaceholder',
        tooltip: 'mineruApiTokenTip',
      },
      {
        name: 'mineru_output_dir',
        label: 'mineruOutputDir',
        type: FormFieldType.Text,
        required: false,
        placeholder: 'mineruOutputDirPlaceholder',
      },
      {
        name: 'mineru_backend',
        label: 'mineruBackend',
        type: FormFieldType.Select,
        required: true,
        defaultValue: 'pipeline',
        placeholder: 'mineruSelectBackend',
        options: [
          { label: 'pipeline (MinerU 3.x)', value: 'pipeline' },
          { label: 'vlm-engine (MinerU 3.x)', value: 'vlm-engine' },
          { label: 'hybrid-engine (MinerU 3.x)', value: 'hybrid-engine' },
          {
            label: 'vlm-http-client (MinerU 3.x)',
            value: 'vlm-http-client',
          },
          {
            label: 'hybrid-http-client (MinerU 3.x)',
            value: 'hybrid-http-client',
          },
          { label: 'basic (MinerU 4)', value: 'basic' },
          { label: 'standard (MinerU 4)', value: 'standard' },
          { label: 'advanced (MinerU 4)', value: 'advanced' },
          { label: 'flash (MinerU 4)', value: 'flash' },
        ],
        validation: { message: 'mineruBackendMessage' },
      },
      {
        name: 'mineru_server_url',
        label: 'mineruServerUrl',
        type: FormFieldType.Text,
        required: false,
        placeholder: 'mineruServerUrlPlaceholder',
        shouldRender: (values: any) =>
          values?.mineru_backend === 'vlm-http-client' ||
          values?.mineru_backend === 'hybrid-http-client',
        validation: { message: 'mineruServerUrlMessage' },
      },
      {
        name: 'mineru_delete_output',
        label: 'mineruDeleteOutput',
        type: FormFieldType.Switch,
        required: false,
        defaultValue: true,
      },
    ],
    verifyTransform: (values) => ({
      apiKey: buildMineruApiKey(values),
      baseUrl: values.mineru_apiserver,
      modelInfo: [],
    }),
    submitTransform: (values) => ({
      instance_name: values.instance_name,
      llm_factory: LLMFactory.MinerU,
      api_key: buildMineruApiKey(values),
      base_url: values.mineru_apiserver ?? '',
      model_info: [],
    }),
    echoTransform: (instance) => {
      const obj = parseApiKeyAsObject(instance.api_key_config) ?? {};
      const rawDelete = obj.mineru_delete_output;
      return {
        mineru_apiserver:
          typeof instance.base_url === 'string' && instance.base_url.trim()
            ? instance.base_url
            : (obj.mineru_apiserver ?? ''),
        mineru_api_token: obj.mineru_api_token ?? '',
        mineru_output_dir: obj.mineru_output_dir ?? '',
        mineru_backend: obj.mineru_backend ?? 'pipeline',
        mineru_server_url: obj.mineru_server_url ?? '',
        mineru_delete_output:
          rawDelete === undefined
            ? true
            : rawDelete === '1' || rawDelete === true,
      };
    },
  },

  // ============ SoMark ============
  [LLMFactory.SoMark]: {
    llmFactory: LLMFactory.SoMark,
    title: 'SoMark',
    fields: [
      {
        name: 'instance_name',
        label: 'instanceName',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'instanceNameMessage',
        tooltip: 'instanceNameTip',
        validation: { message: 'instanceNameMessage' },
      },
      {
        name: 'api_key',
        label: 'somark.apiKey',
        type: FormFieldType.Password,
        required: false,
        placeholder: 'somark.apiKeyPlaceholder',
        shouldRender: 'hideWhenInstanceExists',
      },
      {
        name: 'base_url',
        label: 'somark.baseUrl',
        type: 'inputSelect',
        required: true,
        placeholder: 'somark.baseUrlPlaceholder',
        shouldRender: 'hideWhenInstanceExists',
        validation: { message: 'somark.baseUrlMessage' },
      },
    ],
    verifyTransform: (values) => ({
      apiKey: values.api_key ?? '',
      baseUrl: values.base_url,
      modelInfo: [],
    }),
    submitTransform: (values) => ({
      instance_name: values.instance_name,
      llm_factory: LLMFactory.SoMark,
      api_key: values.api_key ?? '',
      base_url: values.base_url,
      model_info: [],
    }),
  },

  // ============ Unlimited-OCR-2 ============
  [LLMFactory.UnlimitedOCR]: {
    llmFactory: LLMFactory.UnlimitedOCR,
    title: 'Unlimited-OCR-2',
    fields: [
      {
        name: 'instance_name',
        label: 'instanceName',
        type: FormFieldType.Text,
        required: true,
        placeholder: 'instanceNameMessage',
        tooltip: 'instanceNameTip',
        validation: { message: 'instanceNameMessage' },
      },
      {
        name: 'unlimited_ocr_server_url',
        label: 'baseUrl',
        type: FormFieldType.Text,
        required: true,
        defaultValue: 'http://127.0.0.1:18000',
        placeholder: 'unlimitedOcrServerUrlPlaceholder',
        validation: { message: 'unlimitedOcrServerUrlMessage' },
      },
      {
        name: 'unlimited_ocr_api_key',
        label: 'apiKey',
        type: FormFieldType.Password,
        required: false,
        placeholder: 'apiKeyPlaceholder',
      },
    ],
    verifyTransform: (values) => {
      const cfg: Record<string, any> = {};
      if (values.unlimited_ocr_server_url) {
        cfg.unlimited_ocr_server_url = values.unlimited_ocr_server_url;
        cfg.unlimited_ocr_apiserver = values.unlimited_ocr_server_url;
      }
      if (values.unlimited_ocr_api_key) {
        cfg.unlimited_ocr_api_key = values.unlimited_ocr_api_key;
      }
      return {
        apiKey: cfg,
        baseUrl: values.unlimited_ocr_server_url,
        modelInfo: [],
      };
    },
    submitTransform: (values) => {
      const cfg: Record<string, any> = {};
      if (values.unlimited_ocr_server_url) {
        cfg.unlimited_ocr_server_url = values.unlimited_ocr_server_url;
        cfg.unlimited_ocr_apiserver = values.unlimited_ocr_server_url;
      }
      if (values.unlimited_ocr_api_key) {
        cfg.unlimited_ocr_api_key = values.unlimited_ocr_api_key;
      }
      return {
        instance_name: values.instance_name,
        llm_factory: LLMFactory.UnlimitedOCR,
        api_key: cfg,
        base_url: values.unlimited_ocr_server_url ?? '',
        model_info: [],
      };
    },
    echoTransform: (instance) => {
      const obj = parseApiKeyAsObject(instance.api_key_config) ?? {};
      return {
        unlimited_ocr_server_url:
          obj.unlimited_ocr_server_url ??
          obj.unlimited_ocr_apiserver ??
          instance.base_url ??
          'http://127.0.0.1:18000',
        unlimited_ocr_api_key: obj.unlimited_ocr_api_key ?? '',
      };
    },
  },
};
