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
 * Invoke parameters are persisted as `variables: [{key, ref?, value?, type?}]`,
 * the shape the Go component validates. The form edits them as a JSON object
 * keyed by parameter name so parameters can be pasted from Postman, curl, or
 * API docs; these helpers convert between the two representations.
 */

export const RefDescriptorKey = '$ref';
export const RefDescriptorTypeKey = 'type';

/** Narrows JSON output to an object; arrays and null are not parameter maps. */
export function isInvokeParamsObject(
  value: unknown,
): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

export type InvokeVariableRow = {
  key: string;
  ref?: string;
  value?: unknown;
  type?: 'string' | 'object';
};

export enum InvokeParamsIssueType {
  InvalidJson = 'flow.invokeParamsInvalidJson',
  NotObject = 'flow.invokeParamsNotObject',
  BlankKey = 'flow.invokeParamsBlankKey',
  NullValue = 'flow.invokeParamsNullValue',
  EmptyValue = 'flow.invokeParamsEmptyValue',
  InvalidRef = 'flow.invokeParamsInvalidRef',
  InvalidRefType = 'flow.invokeParamsInvalidRefType',
}

export type InvokeParamsIssue = {
  key?: string;
  type: InvokeParamsIssueType;
};

export type InvokeParamsParseResult = {
  rows: InvokeVariableRow[];
  issues: InvokeParamsIssue[];
};

/** Reads the persisted rows defensively; malformed rows are dropped. */
export function readInvokeVariableRows(raw: unknown): InvokeVariableRow[] {
  if (!Array.isArray(raw)) {
    return [];
  }

  return raw.flatMap((entry) => {
    if (!isInvokeParamsObject(entry)) {
      return [];
    }

    const row: InvokeVariableRow = {
      key: typeof entry.key === 'string' ? entry.key : '',
    };
    if (typeof entry.ref === 'string' && entry.ref) {
      row.ref = entry.ref;
    }
    if ('value' in entry) {
      row.value = entry.value;
    }
    if (entry.type === 'object' || entry.type === 'string') {
      row.type = entry.type;
    }

    return [row];
  });
}

/**
 * Renders the persisted rows as the editable JSON object. Rows sharing a key
 * collapse into the last one, and rows without a key are skipped — both are
 * already invalid for the backend and cannot be expressed in a JSON object.
 */
export function formatInvokeParamsJson(rows: InvokeVariableRow[]): string {
  const params: Record<string, unknown> = {};

  for (const row of rows) {
    if (!row.key.trim()) {
      continue;
    }
    params[row.key] = rowValue(row);
  }

  return JSON.stringify(params, null, 2);
}

/**
 * Parses the editable JSON object into persisted rows. Returns no rows when
 * the text is not a JSON object; row-level issues are reported separately so
 * the editor can point at the offending parameter.
 */
export function parseInvokeParamsJson(text: string): InvokeParamsParseResult {
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    return {
      rows: [],
      issues: [{ type: InvokeParamsIssueType.InvalidJson }],
    };
  }

  if (!isInvokeParamsObject(parsed)) {
    return {
      rows: [],
      issues: [{ type: InvokeParamsIssueType.NotObject }],
    };
  }

  const rows: InvokeVariableRow[] = [];
  const issues: InvokeParamsIssue[] = [];

  for (const [key, value] of Object.entries(parsed)) {
    if (!key.trim()) {
      issues.push({ key, type: InvokeParamsIssueType.BlankKey });
      continue;
    }

    if (value === null) {
      issues.push({ key, type: InvokeParamsIssueType.NullValue });
      continue;
    }

    if (isRefDescriptor(value)) {
      const ref = value[RefDescriptorKey];
      if (typeof ref !== 'string' || !ref.trim()) {
        issues.push({ key, type: InvokeParamsIssueType.InvalidRef });
        continue;
      }
      const refType = value[RefDescriptorTypeKey];
      if (
        refType !== undefined &&
        refType !== 'string' &&
        refType !== 'object'
      ) {
        issues.push({ key, type: InvokeParamsIssueType.InvalidRefType });
        continue;
      }
      rows.push(
        refType === 'object'
          ? { key, ref: ref.trim(), type: 'object' }
          : { key, ref: ref.trim() },
      );
      continue;
    }

    if (isInvokeParamsObject(value)) {
      rows.push({ key, type: 'object', value });
      continue;
    }

    if (typeof value === 'string' && !value.trim()) {
      issues.push({ key, type: InvokeParamsIssueType.EmptyValue });
      continue;
    }

    rows.push({ key, type: 'string', value });
  }

  return { rows, issues };
}

function rowValue(row: InvokeVariableRow): unknown {
  const ref = typeof row.ref === 'string' ? row.ref.trim() : '';
  if (ref) {
    return row.type === 'object'
      ? { [RefDescriptorKey]: ref, [RefDescriptorTypeKey]: 'object' }
      : { [RefDescriptorKey]: ref };
  }

  if (row.type === 'object' && typeof row.value === 'string') {
    const parsed = tryParseObject(row.value);
    if (parsed) {
      return parsed;
    }
  }

  return row.value === undefined ? null : row.value;
}

function tryParseObject(text: string): Record<string, unknown> | undefined {
  try {
    const parsed: unknown = JSON.parse(text);
    return isInvokeParamsObject(parsed) ? parsed : undefined;
  } catch {
    return undefined;
  }
}

// A reference descriptor is a literal object whose only keys are `$ref` and an
// optional `type`; a real payload object that carries those keys is
// indistinguishable and is treated as a reference.
function isRefDescriptor(value: unknown): value is Record<string, unknown> {
  if (!isInvokeParamsObject(value)) {
    return false;
  }
  const keys = Object.keys(value);
  return (
    keys.length <= 2 &&
    Object.prototype.hasOwnProperty.call(value, RefDescriptorKey) &&
    keys.every(
      (key) => key === RefDescriptorKey || key === RefDescriptorTypeKey,
    )
  );
}
