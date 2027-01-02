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
import get from 'lodash/get';
import isEmpty from 'lodash/isEmpty';
import isPlainObject from 'lodash/isPlainObject';
import {
  isAutomatioOperator,
  isAutomatioToolRecord,
} from '../automatio-tool-name';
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
import {
  isContextDevOperator,
  isContextDevToolRecord,
} from '../contextdev-tool-name';
import { isSerpWizOperator } from '../serpwiz-tool-name';
import {
  agentToolFunctionName,
  goAgentToolNames,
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
    isGainflowOperator(value) ||
    isOctenOperator(value) ||
    isScrapeDoOperator(value) ||
    isContextDevOperator(value) ||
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
    isScrapeDoToolRecord(tool) ||
    isContextDevToolRecord(tool)
  );
}

const ContextDevRegistryKey = 'contextdev_extract';

function agentToolLookupKey(tool: unknown): string | undefined {
  if (typeof tool === 'string') return tool.trim().toLowerCase();
  const component = embeddedToolName(tool);
  const componentName: unknown = get(tool, 'component_name');
  if (
    !component ||
    (typeof componentName === 'string' &&
      componentName.trim().toLowerCase() === Operator.Agent.toLowerCase())
  ) {
    return undefined;
  }
  return (agentToolFunctionName(tool) ?? component).toLowerCase();
}

function findToolOverride(toolParams: unknown, key: string) {
  if (!isPlainObject(toolParams)) return undefined;
  for (const [name, params] of Object.entries(
    toolParams as Record<string, unknown>,
  )) {
    if (
      name.trim().toLowerCase() === key &&
      isPlainObject(params) &&
      !isEmpty(params)
    ) {
      return { name, params: params as Record<string, unknown> };
    }
  }
}

export function contextDevToolOverride(
  tool: unknown,
  toolParams: unknown,
  tools: readonly unknown[],
) {
  if (!isContextDevToolRecord(tool)) return undefined;

  const lookupKey = agentToolLookupKey(tool);
  if (!lookupKey) return undefined;

  const canvasAlias = Operator.ContextDevExtract.toLowerCase();
  // BuildAll prefers the canonical key unless multiple entries share it.
  const canonicalOverride =
    lookupKey === canvasAlias &&
    tools.filter((entry) => {
      const key = agentToolLookupKey(entry);
      return key === canvasAlias || key === ContextDevRegistryKey;
    }).length === 1
      ? findToolOverride(toolParams, ContextDevRegistryKey)
      : undefined;

  const override = canonicalOverride ?? findToolOverride(toolParams, lookupKey);
  if (!override) return undefined;

  const component = embeddedToolName({
    component_name: override.params.component_name,
  });
  return {
    ...override,
    // An override can redirect the factory. Never edit another provider's key.
    isContextDev: isContextDevOperator(
      component && goAgentToolNames.has(component.toLowerCase())
        ? component
        : lookupKey,
    ),
  };
}

export function embeddedApiKey(
  tool: unknown,
  toolParams: unknown,
  tools: readonly unknown[],
): unknown {
  // A nonempty override replaces the entire inline parameter map.
  const params =
    contextDevToolOverride(tool, toolParams, tools)?.params ??
    get(tool, 'params');
  return get(params, 'api_key');
}

// The tool constructors trim the key, so whitespace alone is a missing key.
export function isBlankApiKey(value: unknown): boolean {
  return typeof value !== 'string' || !value.trim();
}
