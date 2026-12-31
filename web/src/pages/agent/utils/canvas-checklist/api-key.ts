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

import { Operator } from '@/constants/agent';
import {
  isAutomatioOperator,
  isAutomatioToolRecord,
} from '../automatio-tool-name';
import { isFamulorOperator, isFamulorToolRecord } from '../famulor-tool-name';
import { isGainflowOperator } from '../gainflow-tool-name';
import { isOctenOperator } from '../octen-tool-name';
import {
  embeddedToolName,
  isPerplexityOperator,
} from '../perplexity-tool-name';
import {
  isScrapeDoOperator,
  isScrapeDoToolRecord,
} from '../scrapedo-tool-name';
import { isSerpWizOperator } from '../serpwiz-tool-name';
import {
  agentToolFunctionName,
  isTinyFishOperator,
} from '../tinyfish-tool-name';

// Tools whose API key is required by the service, on the canvas and inside an
// agent's tool list alike — an empty key always fails at run time.
const ApiKeyRequiredOperators: string[] = [
  Operator.PerplexitySearch,
  Operator.SofyaSearch,
  Operator.Search1APISearch,
  Operator.SearchApiSearch,
  Operator.SpecStreamSearch,
  Operator.SpecStreamExtract,
];

export function isApiKeyRequiredOperator(value: unknown): boolean {
  if (typeof value !== 'string') {
    return false;
  }
  return (
    ApiKeyRequiredOperators.includes(value) ||
    isPerplexityOperator(value) ||
    isAutomatioOperator(value) ||
    isFamulorOperator(value) ||
    isGainflowOperator(value) ||
    isOctenOperator(value) ||
    isScrapeDoOperator(value) ||
    isSerpWizOperator(value) ||
    isTinyFishOperator(value)
  );
}

// The run falls back to a tool's function name, so a record without a known
// component can still be an Automatio or a Scrape.do tool.
export function isApiKeyRequiredTool(tool: unknown): boolean {
  return (
    isApiKeyRequiredOperator(embeddedToolName(tool)) ||
    isAutomatioToolRecord(tool) ||
    isFamulorToolRecord(tool) ||
    isScrapeDoToolRecord(tool)
  );
}

// The tool constructors trim the key, so whitespace alone is a missing key.
export function isBlankApiKey(value: unknown): boolean {
  return typeof value !== 'string' || !value.trim();
}

const isRecord = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

// The Agent replaces Famulor's whole parameter map when tool_params contains
// an entry for the function name. Other tools keep their existing checklist.
export function embeddedToolApiKey(
  tool: Record<string, any>,
  form: Record<string, any> | undefined,
): unknown {
  if (!isFamulorToolRecord(tool)) {
    return tool?.params?.api_key;
  }
  const key = (agentToolFunctionName(tool) || embeddedToolName(tool) || '')
    .trim()
    .toLowerCase();
  const tools: unknown[] = Array.isArray(form?.tools) ? form.tools : [];
  const ownedByString = tools.some(
    (item) => typeof item === 'string' && item.trim().toLowerCase() === key,
  );
  const first = tools.find((item) => {
    if (!isRecord(item)) return false;
    const name = agentToolFunctionName(item) || embeddedToolName(item) || '';
    return name.trim().toLowerCase() === key;
  });
  if (!ownedByString && first === tool && isRecord(form?.tool_params)) {
    for (const [name, value] of Object.entries(form.tool_params)) {
      if (
        name.trim().toLowerCase() === key &&
        isRecord(value) &&
        Object.keys(value).length > 0
      ) {
        return value.api_key;
      }
    }
  }
  return tool?.params?.api_key;
}

// Resolve imported Famulor entries, including string entries and objects whose
// tool_params select Famulor through a different function name.
export function resolvedFamulorApiKeyCheck(
  tool: unknown,
  form: Record<string, any> | undefined,
): { required: boolean; apiKey: unknown } | undefined {
  const isString = typeof tool === 'string';
  if (!isString && !isRecord(tool)) return undefined;
  const record = isRecord(tool) ? tool : undefined;
  const name = isString
    ? tool
    : agentToolFunctionName(record) || embeddedToolName(record) || '';
  const key = name.trim().toLowerCase();
  if (!key) return undefined;
  const tools: unknown[] = Array.isArray(form?.tools) ? form.tools : [];
  let override: Record<string, unknown> | undefined;
  if (isRecord(form?.tool_params)) {
    for (const [n, value] of Object.entries(form.tool_params)) {
      if (
        n.trim().toLowerCase() === key &&
        isRecord(value) &&
        Object.keys(value).length > 0
      ) {
        override = value;
        break;
      }
    }
  }
  if (isString) {
    const component =
      typeof override?.component_name === 'string' && override.component_name
        ? override.component_name
        : tool;
    if (isFamulorOperator(component)) {
      return { required: true, apiKey: override?.api_key };
    }
    return undefined;
  }
  if (!record || !override) return undefined;
  if (
    tools.some(
      (item) => typeof item === 'string' && item.trim().toLowerCase() === key,
    )
  ) {
    return undefined;
  }
  const first = tools.find((item) => {
    if (!isRecord(item)) return false;
    const n = agentToolFunctionName(item) || embeddedToolName(item) || '';
    return n.trim().toLowerCase() === key;
  });
  if (first !== tool) return undefined;
  if (embeddedToolName(record)?.trim().toLowerCase() === 'retrieval') {
    return undefined;
  }
  if (isFamulorOperator(override.component_name)) {
    return { required: true, apiKey: override.api_key };
  }
  return undefined;
}
