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

import type { ReactNode } from 'react';

type PromptVariableOptionLike = {
  label: string;
  value: string;
  parentLabel?: string | ReactNode;
  icon?: ReactNode;
  type?: string;
};

type PromptVariablePathParts = {
  rootValue: string;
  pathSuffix: string;
};

type PromptVariableLeadingPathMatch = {
  pathSuffix: string;
  remainingText: string;
};

const PromptVariableLeadingPathRegex =
  /^(?<pathSuffix>(?:\.(?:\d+|[A-Za-z_][A-Za-z0-9_]*))+)/;

function splitPromptVariablePath(value: string): PromptVariablePathParts {
  const [nodeId, variable = ''] = value.split('@');

  if (!nodeId || !variable) {
    return { rootValue: value, pathSuffix: '' };
  }

  const dotIndex = variable.indexOf('.');
  if (dotIndex < 0) {
    return { rootValue: value, pathSuffix: '' };
  }

  return {
    rootValue: `${nodeId}@${variable.slice(0, dotIndex)}`,
    pathSuffix: variable.slice(dotIndex),
  };
}

export function extractLeadingPromptVariablePath(
  text: string,
): PromptVariableLeadingPathMatch | undefined {
  const match = PromptVariableLeadingPathRegex.exec(text);
  const pathSuffix = match?.groups?.pathSuffix;

  if (!pathSuffix) {
    return undefined;
  }

  return {
    pathSuffix,
    remainingText: text.slice(pathSuffix.length),
  };
}

export function appendPromptVariablePath(
  option: PromptVariableOptionLike,
  pathSuffix: string,
): PromptVariableOptionLike {
  if (!pathSuffix) {
    return option;
  }

  return {
    ...option,
    value: `${option.value}${pathSuffix}`,
    label: `${option.label}${pathSuffix}`,
  };
}

export function resolvePromptVariableOption(
  value: string,
  options: PromptVariableOptionLike[],
): PromptVariableOptionLike | undefined {
  const exactMatch = options.find((option) => option.value === value);
  if (exactMatch) {
    return exactMatch;
  }

  const { rootValue, pathSuffix } = splitPromptVariablePath(value);
  if (!pathSuffix) {
    return undefined;
  }

  const rootOption = options.find((option) => option.value === rootValue);
  if (!rootOption) {
    return undefined;
  }

  return appendPromptVariablePath(rootOption, pathSuffix);
}
