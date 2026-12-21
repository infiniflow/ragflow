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

import { z } from 'zod';

// Persisted rows follow the Go Invoke contract: key plus an optional upstream
// reference or literal value, with object values parsed into JSON.
export const VariableFormSchema = z.object({
  key: z.string(),
  ref: z.string().optional(),
  value: z.unknown().optional(),
  type: z.enum(['string', 'object']).optional(),
});

// {user_id} or {component@variable}
const placeholderRegex = /\{([a-zA-Z_][a-zA-Z0-9_.@-]*)\}/g;
const AllowedUrlProtocols = new Set(['http:', 'https:']);

/**
 * A URL the Go Invoke component can request after the orchestrator resolves its
 * `{...}` references: an http(s) scheme plus a host. A value made up entirely
 * of placeholders defers both to the upstream variable, so there is no URL left
 * to parse here and it counts as valid.
 */
export function isValidInvokeUrl(value: string): boolean {
  const trimmed = value.trim();
  if (!trimmed) {
    return false;
  }

  if (trimmed.includes('{') || trimmed.includes('}')) {
    if (![...trimmed.matchAll(placeholderRegex)].length) {
      return false;
    }
    if (
      (trimmed.match(/{/g) ?? []).length !== (trimmed.match(/}/g) ?? []).length
    ) {
      return false;
    }
    if (!trimmed.replace(placeholderRegex, '').trim()) {
      return true;
    }
    return isHttpUrl(trimmed.replace(placeholderRegex, 'placeholder'));
  }

  return isHttpUrl(trimmed);
}

function isHttpUrl(value: string): boolean {
  try {
    const parsed = new URL(value);
    return AllowedUrlProtocols.has(parsed.protocol) && parsed.hostname !== '';
  } catch {
    return false;
  }
}

const urlValidation = z.string().refine(isValidInvokeUrl, {
  message: 'Must be a valid URL or URL with variable placeholders',
});

export const FormSchema = z.object({
  url: urlValidation,
  method: z.string(),
  timeout: z.number(),
  headers: z.string(),
  proxy: z.string().url(),
  clean_html: z.boolean(),
  variables: z.array(VariableFormSchema),
});

export type FormSchemaType = z.infer<typeof FormSchema>;

// Inserts a reference entry into the JSON parameter object.
export const AddVariableFormSchema = z.object({
  key: z.string(),
  ref: z.string(),
});

export type AddVariableFormValues = z.infer<typeof AddVariableFormSchema>;
