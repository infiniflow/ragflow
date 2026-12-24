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

import { AgentDialogueMode, WebhookSecurityAuthType } from '../constant';
import { BeginFormSchemaType } from '../form/begin-form/schema';
import { BeginQuery } from '../interface';

function transformRequestSchemaToJsonschema(
  schema: BeginFormSchemaType['schema'],
) {
  const jsonSchema: Record<string, any> = {};
  Object.entries(schema || {}).forEach(([key, value]) => {
    if (Array.isArray(value)) {
      jsonSchema[key] = {
        type: 'object',
        required: value.filter((x) => x.required).map((x) => x.key),
        properties: value.reduce<Record<string, any>>((pre, cur) => {
          pre[cur.key] = { type: cur.type };
          return pre;
        }, {}),
      };
    }
  });

  return jsonSchema;
}

export function transformBeginParams(params: BeginFormSchemaType) {
  if (params.mode === AgentDialogueMode.Webhook) {
    const security = params.security;
    const nextSecurity: Omit<
      NonNullable<BeginFormSchemaType['security']>,
      'ip_whitelist' | 'jwt'
    > & {
      ip_whitelist?: string[];
      jwt?: Omit<
        NonNullable<BeginFormSchemaType['security']>['jwt'],
        'required_claims'
      > & {
        required_claims?: string[];
      };
    } = {
      ...((security ?? {}) as Omit<
        NonNullable<BeginFormSchemaType['security']>,
        'ip_whitelist' | 'jwt'
      >),
      ip_whitelist: (params.security?.ip_whitelist ?? []).map((x) => x.value),
    };

    if (params.security?.auth_type === WebhookSecurityAuthType.Jwt) {
      nextSecurity.jwt = {
        ...security?.jwt,
        required_claims: (security?.jwt?.required_claims ?? []).map(
          (x) => x.value,
        ),
      };
    }
    if (
      params.security?.auth_type === WebhookSecurityAuthType.None &&
      params.security?.allow_anonymous
    ) {
      nextSecurity.allow_anonymous = true;
    } else {
      delete nextSecurity.allow_anonymous;
    }
    return {
      ...params,
      schema: transformRequestSchemaToJsonschema(params.schema),
      security: nextSecurity,
    };
  }

  return {
    ...params,
  };
}

export function transformArrayToObject(
  list?: Array<{ key: string; value: string }>,
) {
  if (!Array.isArray(list)) return {};
  return list?.reduce<Record<string, any>>((pre, cur) => {
    if (cur.key) {
      pre[cur.key] = cur.value;
    }
    return pre;
  }, {});
}

export function buildBeginQueryWithObject(
  inputs: Record<string, BeginQuery>,
  values: BeginQuery[],
) {
  const nextInputs = Object.keys(inputs).reduce<Record<string, BeginQuery>>(
    (pre, key) => {
      const item = values.find((x) => x.key === key);
      if (item) {
        pre[key] = { ...item };
      }
      return pre;
    },
    {},
  );

  return nextInputs;
}
