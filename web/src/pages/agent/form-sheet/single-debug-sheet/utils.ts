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

import { Operator, VariableRegex } from '../../constant';
import { buildBeginInputListFromObject } from '../../form/begin-form/utils';
import { CodeOutputContract } from '../../form/code-form/utils';

export function buildDebugInputList(
  inputForm: Record<string, any>,
  configuredValues: Record<string, any> = {},
) {
  return buildBeginInputListFromObject(inputForm).map((input) => {
    const value = configuredValues[input.key] ?? input.value;
    // A single-block test needs concrete runtime inputs, not unresolved templates.
    const unresolved =
      typeof value === 'string' &&
      (value.match(VariableRegex) !== null ||
        value.includes('{%') ||
        /^(?:begin@\S+|[A-Za-z][A-Za-z0-9_]*:[A-Za-z0-9][A-Za-z0-9_-]*@\S+|(?:sys|env)\.\S+)$/.test(
          value,
        ));
    return { ...input, value: unresolved ? undefined : value };
  });
}

const SYSTEM_OUTPUT_NAMES = new Set([
  '_ERROR',
  '_ARTIFACTS',
  'attachments',
  '_ATTACHMENT_CONTENT',
]);

export type GroupedCodeExecDebugOutput = {
  expectedType: string;
  actualType: string;
  rawResult: unknown;
  content: string;
  systemOutputs: Record<string, unknown>;
};

export function groupCodeExecDebugOutput(
  data: Record<string, unknown> | undefined,
  contract: CodeOutputContract | null,
): GroupedCodeExecDebugOutput {
  const businessName = contract?.name ?? '';
  const source = data ?? {};
  const systemOutputs = Object.fromEntries(
    Object.entries(source).filter(([key]) => SYSTEM_OUTPUT_NAMES.has(key)),
  );

  return {
    expectedType: contract?.type ?? '',
    actualType: String(source.actual_type ?? ''),
    rawResult:
      source.raw_result ?? (businessName ? source[businessName] : undefined),
    content: String(source.content ?? ''),
    systemOutputs,
  };
}

export function shouldUseCodeExecDebugLayout(label?: string): boolean {
  return label === Operator.Code;
}
