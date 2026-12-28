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
/**
 * @deprecated This file will be deprecated. Please use `@web/src/utils/next-request.ts` instead.
 */

import message from '@/components/ui/message';
import { Authorization } from '@/constants/authorization';
import { ResponseCode } from '@/constants/response';
import { redirectToLogin } from '@/ee/utils/private-util';
import { handleEnterpriseResponseError } from '@/ee/utils/response-private';
import { ResponseType } from '@/interfaces/database/base';
import i18n from '@/locales/config';
import authorizationUtil, {
  getAuthorization,
} from '@/utils/authorization-util';
import notification from '@/utils/notification';
import { RequestMethod, extend } from 'umi-request';
import { convertTheKeysOfTheObjectToSnake, isFormData } from './common-util';
import { setCachedLlmList } from './llm-cache';
import { addTenantParams } from './llm-util';

const FAILED_TO_FETCH = 'Failed to fetch';

export const RetcodeMessage = {
  200: i18n.t('message.200'),
  201: i18n.t('message.201'),
  202: i18n.t('message.202'),
  204: i18n.t('message.204'),
  400: i18n.t('message.400'),
  401: i18n.t('message.401'),
  403: i18n.t('message.403'),
  404: i18n.t('message.404'),
  406: i18n.t('message.406'),
  410: i18n.t('message.410'),
  413: i18n.t('message.413'),
  422: i18n.t('message.422'),
  500: i18n.t('message.500'),
  502: i18n.t('message.502'),
  503: i18n.t('message.503'),
  504: i18n.t('message.504'),
};
export type ResultCode =
  | 200
  | 201
  | 202
  | 204
  | 400
  | 401
  | 403
  | 404
  | 406
  | 410
  | 413
  | 422
  | 500
  | 502
  | 503
  | 504;

const errorHandler = (error: {
  response: Response;
  message: string;
}): Response => {
  const { response } = error;
  if (error.message === FAILED_TO_FETCH) {
    notification.error({
      description: i18n.t('message.networkAnomalyDescription'),
      message: i18n.t('message.networkAnomaly'),
    });
  } else {
    if (response && response.status) {
      const errorText =
        RetcodeMessage[response.status as ResultCode] || response.statusText;
      const { status, url } = response;
      notification.error({
        message: `${i18n.t('message.requestError')} ${status}: ${url}`,
        description: errorText,
      });
    }
  }
  return response ?? ({ data: { code: 1999 } } as unknown as Response);
};

const request: RequestMethod = extend({
  errorHandler,
  timeout: 300000,
  getResponse: true,
});

// avoid duplicate 401 redirects
let isRedirecting = false;

request.interceptors.request.use((url: string, options: any) => {
  const data = convertTheKeysOfTheObjectToSnake(options.data);
  const params = convertTheKeysOfTheObjectToSnake(options.params);

  // Add tenant parameters to data
  const dataWithTenantParams = isFormData(data)
    ? data
    : addTenantParams(data, url);

  return {
    url,
    options: {
      ...options,
      data: dataWithTenantParams,
      params,
      headers: {
        ...(options.skipToken
          ? undefined
          : { [Authorization]: getAuthorization() }),
        ...options.headers,
      },
      interceptors: true,
    },
  };
});

request.interceptors.response.use(async (response: Response, options: any) => {
  if (response?.status === 413 || response?.status === 504) {
    if (!options.noToast) {
      return response;
    }
  }

  // Handle HTTP 401
  if (response?.status === 401) {
    if (!isRedirecting) {
      isRedirecting = true;

      const data = await response
        .clone()
        .json()
        .catch(() => ({}));

      const messageText = data?.message || RetcodeMessage[401];
      notification.error({
        message: messageText,
        description: messageText,
        duration: 3,
      });
      authorizationUtil.removeAll();
      redirectToLogin();
    }

    return response;
  }

  if (options.responseType === 'blob') {
    return response;
  }

  // Per-request opt-out for response codes that the caller handles itself
  // (e.g. a vanished folder on a list request is a normal navigation case,
  // not a user-facing error).
  const skipErrorCodes = options?.skipErrorCodes as number[] | undefined;

  const data: ResponseType = await response?.clone()?.json();

  // Update LLM list cache when fetching my_llm or llm_list
  if (data?.code === 0 && data?.data) {
    const url = response?.url || '';
    if (url.includes('/v1/llm/my_llms') || url.includes('/v1/llm/list')) {
      setCachedLlmList(data.data);
    }
  }

  if (data?.code === 100) {
    if (!options.noToast) {
      message.error(data?.message);
    }
  } else if (data?.code === 401) {
    if (!isRedirecting) {
      isRedirecting = true;
      notification.error({
        message: data?.message,
        description: data?.message,
        duration: 3,
      });
      authorizationUtil.removeAll();
      redirectToLogin();
    }
    authorizationUtil.removeAll();
    redirectToLogin();
  } else if (
    data?.code === ResponseCode.Warning &&
    !skipErrorCodes?.includes(data?.code)
  ) {
    if (!options.noToast) {
      notification.warning({
        message: `${i18n.t('message.hint')} : ${data?.code}`,
        description: data?.message,
        duration: 3,
      });
    }
  } else if (data?.code !== 0 && !skipErrorCodes?.includes(data?.code)) {
    if (!(await handleEnterpriseResponseError(data, options))) {
      if (!options.noToast) {
        notification.error({
          message: `${i18n.t('message.hint')} : ${data?.code}`,
          description: data?.message,
          duration: 3,
        });
      }
    }
  }
  return response;
});

export default request;

export const post = (url: string, body?: any) => {
  return request.post(url, { data: body });
};

export const drop = (url: string, body?: any) => {
  return request.delete(url, { data: body });
};

export const put = () => {};
