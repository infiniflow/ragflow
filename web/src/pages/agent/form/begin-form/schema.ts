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

import { WebhookJWTAlgorithmList } from '@/constants/agent';
import { countBy } from 'lodash';
import { z } from 'zod';
import { isValidIpOrCidr } from './utils';

/** Rejects duplicate field names, ignoring case only for HTTP headers. */
function validateUniqueKeys(
  items: Array<{ key: string }>,
  ctx: z.RefinementCtx,
  ignoreCase = false,
) {
  const keyCounts = countBy(items, (item) =>
    ignoreCase ? item.key.toLowerCase() : item.key,
  );

  items.forEach((item, index) => {
    const key = ignoreCase ? item.key.toLowerCase() : item.key;
    if (key && keyCounts[key] > 1) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: [index, 'key'],
        message: 'The key cannot be repeated!',
      });
    }
  });
}

const WebhookParameterSchema = z.object({
  key: z.string().trim().min(1, 'The key is required!'),
  type: z.string(),
  required: z.boolean(),
});

const WebhookParametersSchema = z
  .array(WebhookParameterSchema)
  .superRefine(validateUniqueKeys)
  .optional();

const WebhookHeadersSchema = z
  .array(
    WebhookParameterSchema.extend({
      key: z
        .string()
        .trim()
        .min(1, 'The key is required!')
        .regex(
          /^[0-9a-zA-Z_-]+$/,
          'Header names may contain only letters, digits, underscores, and hyphens.',
        ),
    }),
  )
  .superRefine((items, ctx) => validateUniqueKeys(items, ctx, true))
  .optional();

export const BeginFormSchema = z.object({
  enablePrologue: z.boolean().optional(),
  prologue: z.string().trim().optional(),
  mode: z.string(),
  layout_recognize: z.string().optional(),
  inputs: z
    .array(
      z.object({
        key: z.string(),
        type: z.string(),
        value: z.string(),
        optional: z.boolean(),
        name: z.string(),
        options: z.array(z.union([z.number(), z.string(), z.boolean()])),
      }),
    )
    .optional(),
  methods: z.array(z.string()).optional(),
  content_types: z.string().optional(),
  security: z
    .object({
      auth_type: z.string(),
      ip_whitelist: z.array(
        z.object({
          value: z.string().trim().refine(isValidIpOrCidr, {
            message: 'Invalid IP address or CIDR block',
          }),
        }),
      ),
      rate_limit: z.object({
        limit: z.number(),
        per: z.string().optional(),
      }),
      max_body_size: z.string(),
      allow_anonymous: z.boolean().optional(),
      jwt: z
        .object({
          algorithm: z.string().default(WebhookJWTAlgorithmList[0]).optional(),
          required_claims: z.array(z.object({ value: z.string() })),
        })
        .optional(),
      hmac: z
        .object({
          header: z.string().optional(),
          secret: z.string().optional(),
        })
        .optional(),
    })
    .optional(),
  schema: z
    .object({
      query: WebhookParametersSchema,
      headers: WebhookHeadersSchema,
      body: WebhookParametersSchema,
    })
    .optional(),
  response: z
    .object({
      status: z
        .number({ invalid_type_error: 'The status is required!' })
        .int('The status must be an integer'),
      // headers_template: z.array(
      //   z.object({ key: z.string(), value: z.string() }),
      // ),
      body_template: z.string().optional(),
    })
    .optional(),
  execution_mode: z.string().optional(),
});

export type BeginFormSchemaType = z.infer<typeof BeginFormSchema>;
