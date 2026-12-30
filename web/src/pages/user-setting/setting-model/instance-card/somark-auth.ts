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

import { FormFieldConfig } from '@/components/dynamic-form';
import { SoMarkAuthStatus } from '@/hooks/use-somark-request';

/** The ways a SoMark instance can get its credential. */
export enum SoMarkAuthMethod {
  SignIn = 'sign-in',
  ApiKey = 'api-key',
  /** The OXR Free API: a fixed address and no credential. */
  Oxr = 'oxr',
}

export const SoMarkOxrBaseUrl = 'https://free-oxr.somark.cn/api/v1';

const OxrHosts = [new URL(SoMarkOxrBaseUrl).host, 'free-oxr.somark.ai'];

export function isSoMarkOxrUrl(url: string) {
  try {
    return OxrHosts.includes(new URL(url).host);
  } catch {
    return false;
  }
}

/** What the credential of a new instance starts with after a sign-in. */
export const SoMarkSessionPrefix = 'somark-session:';

/** The method a saved instance uses. */
export function savedSoMarkMethod(status?: SoMarkAuthStatus) {
  switch (status?.method) {
    case 'oxr':
      return SoMarkAuthMethod.Oxr;
    case 'api_key':
    case 'none':
      return SoMarkAuthMethod.ApiKey;
    default:
      return SoMarkAuthMethod.SignIn;
  }
}

/**
 * Hides the key and the address unless the user enters them. Hidden fields stay
 * in the form, so their values are still saved.
 */
export function soMarkFields(
  fields: FormFieldConfig[],
  method?: SoMarkAuthMethod,
) {
  if (method === SoMarkAuthMethod.ApiKey) return fields;
  return fields.map((field) =>
    ['api_key', 'base_url'].includes(field.name)
      ? { ...field, hidden: true }
      : field,
  );
}
