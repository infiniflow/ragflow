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
import { CanvasIssue, CanvasIssueType, IssueTarget } from './types';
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

type AgentForm = Record<string, any> | undefined;
type ToolRecord = Record<string, unknown>;
type EffectiveAgentTool = {
  component: unknown;
  params?: ToolRecord;
  overridden: boolean;
};

const lookupKey = (name: string) => name.trim().toLowerCase();

function objectLookupKey(tool: ToolRecord): string {
  return lookupKey(agentToolFunctionName(tool) || embeddedToolName(tool) || '');
}

function isChildAgent(tool: ToolRecord): boolean {
  return (
    typeof tool.component_name === 'string' &&
    lookupKey(tool.component_name) === 'agent'
  );
}

function toolOverride(form: AgentForm, key: string): ToolRecord | undefined {
  if (!isRecord(form?.tool_params)) return undefined;
  const found = Object.entries(form.tool_params).find(
    ([name, value]) =>
      lookupKey(name) === key &&
      isRecord(value) &&
      Object.keys(value).length > 0,
  );
  return found?.[1] as ToolRecord | undefined;
}

// String entries own their overrides. Otherwise the first static object with
// the same lookup key receives the override; child Agents are handled separately.
function objectOverride(
  tool: ToolRecord,
  form: AgentForm,
  key: string,
): ToolRecord | undefined {
  const tools: unknown[] = Array.isArray(form?.tools) ? form.tools : [];
  const stringOwnsOverride = tools.some(
    (item) => typeof item === 'string' && lookupKey(item) === key,
  );
  if (stringOwnsOverride) return undefined;
  const first = tools.find(
    (item) =>
      isRecord(item) && !isChildAgent(item) && objectLookupKey(item) === key,
  );
  return first === tool ? toolOverride(form, key) : undefined;
}

function resolveStringTool(
  name: string,
  form: AgentForm,
): EffectiveAgentTool | undefined {
  const key = lookupKey(name);
  if (!key) return undefined;
  const override = toolOverride(form, key);
  const component =
    typeof override?.component_name === 'string' && override.component_name
      ? override.component_name
      : name;
  return { component, params: override, overridden: !!override };
}

function resolveObjectTool(
  tool: ToolRecord,
  form: AgentForm,
): EffectiveAgentTool | undefined {
  if (isChildAgent(tool)) return undefined;
  const component = embeddedToolName(tool);
  const params = isRecord(tool.params) ? tool.params : undefined;
  const key = objectLookupKey(tool);
  const override = key ? objectOverride(tool, form, key) : undefined;
  if (!override || component?.trim().toLowerCase() === 'retrieval') {
    return { component, params, overridden: false };
  }
  return {
    component: override.component_name,
    params: override,
    overridden: true,
  };
}

// Mirrors agentToolsFrom in internal/agent/component/agent.go.
function resolveEffectiveAgentTool(
  tool: unknown,
  form: AgentForm,
): EffectiveAgentTool | undefined {
  if (typeof tool === 'string') return resolveStringTool(tool, form);
  if (isRecord(tool)) return resolveObjectTool(tool, form);
  return undefined;
}

function isFamulorEffective(
  tool: unknown,
  effective?: EffectiveAgentTool,
): boolean {
  if (!effective) return false;
  if (isFamulorOperator(effective.component)) return true;
  return typeof tool !== 'string' && isFamulorToolRecord(tool);
}

function missingEmbeddedApiKey(
  tool: Record<string, any>,
  form: AgentForm,
): boolean {
  if (isRecord(tool) && isChildAgent(tool)) return false;
  const effective = resolveEffectiveAgentTool(tool, form);
  if (isFamulorEffective(tool, effective)) {
    return isBlankApiKey(effective?.params?.api_key);
  }
  return isApiKeyRequiredTool(tool) && isBlankApiKey(tool?.params?.api_key);
}

export function collectEmbeddedApiKeyIssues(
  tool: Record<string, any>,
  form: AgentForm,
  toolTarget: IssueTarget,
  agentName: string,
): CanvasIssue[] {
  if (!missingEmbeddedApiKey(tool, form)) return [];
  const stringTarget =
    typeof tool === 'string'
      ? { nodeName: agentName + ' / ' + tool, operatorLabel: 'Famulor' }
      : {};
  return [
    {
      ...toolTarget,
      ...stringTarget,
      type: CanvasIssueType.MissingRequired,
      messageKey: 'flow.apiKeyMissing',
    },
  ];
}
