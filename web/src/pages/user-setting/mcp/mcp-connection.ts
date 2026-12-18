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

// Editing an imported server must not replace its authentication scheme or
// custom headers unless the user actually changes the token field.
export const TokenMask = '********';

type Connection = {
  headers?: Record<string, string>;
  variables?: Record<string, unknown>;
};

// Resolve arbitrary ${name} and bare $name placeholders against the variables
// to classify the header without rewriting unrelated templates.
function isAuthorizationHeader(
  key: string,
  variables: Record<string, unknown>,
) {
  const lookup = (match: string, name: string) =>
    Object.prototype.hasOwnProperty.call(variables, name)
      ? String(variables[name])
      : match;
  // Braced forms first, then bare $name (require a word-leading name so
  // "$$literal" is not treated as a placeholder).
  const resolved = key
    .replace(/\$\{([^}]*)\}/g, lookup)
    .replace(/\$([A-Za-z][\w ]*)/g, lookup);
  return [key, resolved].some((name) =>
    ['authorization', 'authorization_token'].includes(name.toLowerCase()),
  );
}

export function connectionFields(
  value: string | undefined,
  current: Connection,
) {
  const storedToken = current.variables?.authorization_token;
  const token = value === TokenMask ? storedToken : value;
  const unchanged =
    value === TokenMask || (token || '') === (storedToken || '');
  const headers = { ...current.headers };
  if (!unchanged) {
    for (const key of Object.keys(headers)) {
      if (
        isAuthorizationHeader(key, current.variables ?? {}) ||
        isAuthorizationHeader(key, {
          ...current.variables,
          authorization_token: token,
        })
      ) {
        delete headers[key];
      }
    }
    if (token) headers.Authorization = 'Bearer ${authorization_token}';
  }
  return {
    variables: { ...current.variables, authorization_token: token },
    headers,
  };
}
