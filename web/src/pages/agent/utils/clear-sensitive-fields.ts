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
import { cloneDeepWith, get, isPlainObject } from 'lodash';
import {
  isAutomatioOperator,
  isAutomatioToolRecord,
} from './automatio-tool-name';
import { isExaOperator, isExaToolRecord } from './exa-tool-name';
import { isGainflowOperator, isGainflowToolRecord } from './gainflow-tool-name';
import { isOctenOperator } from './octen-tool-name';
import { isOneCLIOperator, isOneCLIToolRecord } from './onecli-tool-name';
import { embeddedToolName, isPerplexityOperator } from './perplexity-tool-name';
import { isScrapeDoOperator, isScrapeDoToolRecord } from './scrapedo-tool-name';
import {
  isContextDevOperator,
  isContextDevToolRecord,
} from './contextdev-tool-name';
import { isSerpWizOperator, isSerpWizToolRecord } from './serpwiz-tool-name';
import {
  agentToolFunctionName,
  goAgentToolNames,
  isTinyFishOperator,
  isTinyFishToolRecord,
} from './tinyfish-tool-name';

const apiKeyOperators = [
  Operator.TavilySearch,
  Operator.TavilyExtract,
  Operator.Google,
  Operator.KeenableSearch,
  Operator.YouComSearch,
  Operator.SofyaSearch,
  Operator.BGPT,
  Operator.QueritContents,
  Operator.QueritSearch,
];

// Canvas nodes carry the operator under `data.label` and the key under
// `data.form.api_key`, so a graph export has to be sanitized separately from the
// agent-tool records above.
const nodeLabelApiKeyOperators: string[] = [
  Operator.YouComSearch,
  Operator.SofyaSearch,
];

const WebhookSecretFields = {
  token: 'token_value',
  basic_auth: 'password',
  jwt: 'secret',
  hmac: 'secret',
} as const;

function matchesNormalizedAlias(
  value: unknown,
  aliases: readonly string[],
): boolean {
  return (
    typeof value === 'string' &&
    aliases.includes(value.replace(/_/g, '').toLowerCase())
  );
}

const isQueritOperator = (value: unknown) =>
  matchesNormalizedAlias(value, ['querit', 'queritcontents', 'queritsearch']);

const isSearch1APIOperator = (value: unknown) =>
  matchesNormalizedAlias(value, [
    'search1api',
    'search1apisearch',
    'search1apicrawl',
  ]);

const isSearchApiOperator = (value: unknown) =>
  matchesNormalizedAlias(value, ['searchapi', 'searchapisearch']);

const isSpecStreamOperator = (value: unknown) =>
  matchesNormalizedAlias(value, [
    'specstream',
    'specstreamsearch',
    'specstreamextract',
  ]);

const isAnySearchOperator = (value: unknown) =>
  matchesNormalizedAlias(value, [
    'anysearch',
    'anysearchsearch',
    'anysearchdiscover',
    'anysearchextract',
  ]);

const nodeLabelApiKeyPredicates: Array<(value: string) => boolean> = [
  isQueritOperator,
  isSearch1APIOperator,
  isSearchApiOperator,
  isTinyFishOperator,
  isExaOperator,
  isAutomatioOperator,
  isGainflowOperator,
  isScrapeDoOperator,
  isContextDevOperator,
  isSerpWizOperator,
  isOctenOperator,
  isSpecStreamOperator,
  isAnySearchOperator,
  isPerplexityOperator,
  (value) => nodeLabelApiKeyOperators.includes(value),
];

function isNodeLabelApiKeyOperator(value: unknown) {
  return (
    typeof value === 'string' &&
    nodeLabelApiKeyPredicates.some((predicate) => predicate(value))
  );
}

const embeddedApiKeyToolPredicates: Array<
  (value: Record<string, any>) => boolean
> = [
  (value) => apiKeyOperators.includes(value.component_name),
  (value) => isQueritOperator(value.component_name),
  (value) => isSearch1APIOperator(value.component_name),
  (value) => isAnySearchOperator(embeddedToolName(value)),
  (value) => isPerplexityOperator(embeddedToolName(value)),
  isTinyFishToolRecord,
  isOneCLIToolRecord,
  (value) => isSearchApiOperator(embeddedToolName(value)),
  isExaToolRecord,
  isGainflowToolRecord,
  isAutomatioToolRecord,
  isScrapeDoToolRecord,
  isContextDevToolRecord,
  isSerpWizToolRecord,
  (value) => isOctenOperator(embeddedToolName(value)),
  (value) => isSpecStreamOperator(embeddedToolName(value)),
];

function isEmbeddedApiKeyTool(value: Record<string, any>): boolean {
  return embeddedApiKeyToolPredicates.some((predicate) => predicate(value));
}

/** Returns a copy with recognized webhook credentials blanked. */
function clearWebhookSecrets(value: Record<string, any>) {
  const security = value.security;
  if (!isPlainObject(security)) {
    return;
  }

  let changed = false;
  const sanitizedSecurity = { ...security };
  for (const [section, field] of Object.entries(WebhookSecretFields)) {
    const auth = sanitizedSecurity[section];
    if (isPlainObject(auth) && auth[field]) {
      sanitizedSecurity[section] = { ...auth, [field]: '' };
      changed = true;
    }
  }

  if (changed) {
    return { ...value, security: sanitizedSecurity };
  }
}

function normalizedToolKey(value: string) {
  return value.trim().toLowerCase();
}

// A tool whose secret can also arrive through an Agent's `tool_params`.
type ToolParamsSecretOwner = {
  isOperator(value: unknown): boolean;
  isToolRecord(tool: unknown): boolean;
};

const toolParamsSecretOwners: ToolParamsSecretOwner[] = [
  { isOperator: isAutomatioOperator, isToolRecord: isAutomatioToolRecord },
  { isOperator: isExaOperator, isToolRecord: isExaToolRecord },
  { isOperator: isGainflowOperator, isToolRecord: isGainflowToolRecord },
  { isOperator: isScrapeDoOperator, isToolRecord: isScrapeDoToolRecord },
  { isOperator: isContextDevOperator, isToolRecord: isContextDevToolRecord },
  { isOperator: isSerpWizOperator, isToolRecord: isSerpWizToolRecord },
  { isOperator: isTinyFishOperator, isToolRecord: isTinyFishToolRecord },
  // For OneCLI `api_key` holds the agent session's token.
  { isOperator: isOneCLIOperator, isToolRecord: isOneCLIToolRecord },
];

// Agent params may also carry per-tool settings in `tool_params`, keyed by the
// tool name the Agent lists (BuildAll reads `tool_params[name]`). Blank the
// owner's entries there, keyed by an alias or by one of its tools' own name.
function clearToolParamsSecrets(
  value: Record<string, any>,
  { isOperator, isToolRecord }: ToolParamsSecretOwner,
) {
  const toolParams = value.tool_params;
  if (!isPlainObject(toolParams)) {
    return;
  }

  const ownedNames = new Set<string>();
  const tools = Array.isArray(value.tools) ? value.tools : [];
  for (const tool of tools) {
    if (typeof tool === 'string') {
      if (isOperator(tool)) {
        ownedNames.add(normalizedToolKey(tool));
      }
    } else if (isToolRecord(tool)) {
      for (const name of [
        agentToolFunctionName(tool),
        embeddedToolName(tool),
      ]) {
        if (name) {
          ownedNames.add(normalizedToolKey(name));
        }
      }
    }
  }

  let changed = false;
  const sanitized: Record<string, any> = { ...toolParams };
  for (const [key, entry] of Object.entries(
    toolParams as Record<string, any>,
  )) {
    if (!isPlainObject(entry) || !get(entry, 'api_key')) {
      continue;
    }
    // Like BuildByName, only registered components override the tool name.
    // An imported entry can say "Agent" even when its key selects Exa.
    const component =
      typeof entry.component_name === 'string'
        ? normalizedToolKey(entry.component_name)
        : '';
    const buildsOwnedTool = goAgentToolNames.has(component)
      ? isOperator(component)
      : isOperator(key) || ownedNames.has(normalizedToolKey(key));
    if (buildsOwnedTool) {
      sanitized[key] = { ...entry, api_key: '' };
      changed = true;
    }
  }

  if (changed) {
    return { ...value, tool_params: sanitized };
  }
}

function clearAnyToolParamsSecrets(value: Record<string, any>) {
  for (const owner of toolParamsSecretOwners) {
    const sanitized = clearToolParamsSecrets(value, owner);
    if (sanitized) {
      return clearSensitiveFields(sanitized);
    }
  }
}

function clearObjectSecrets(value: Record<string, any>) {
  // A sub-Agent can have both a model key and nested tool credentials.
  if (
    typeof value.component_name === 'string' &&
    value.component_name.trim().toLowerCase() === 'agent' &&
    value.params?.api_key
  ) {
    return clearSensitiveFields({
      ...value,
      params: { ...value.params, api_key: '' },
    });
  }

  if (isEmbeddedApiKeyTool(value) && get(value, 'params.api_key')) {
    return { ...value, params: { ...value.params, api_key: '' } };
  }

  if (
    isNodeLabelApiKeyOperator(get(value, 'data.label')) &&
    get(value, 'data.form.api_key')
  ) {
    return {
      ...value,
      data: {
        ...value.data,
        form: {
          ...value.data.form,
          api_key: '',
        },
      },
    };
  }

  return clearAnyToolParamsSecrets(value) ?? clearWebhookSecrets(value);
}

/** Returns a copy of the DSL with recognized credentials removed. */
export function clearSensitiveFields<T>(obj: T): T {
  return cloneDeepWith(obj, (value) =>
    isPlainObject(value) ? clearObjectSecrets(value) : undefined,
  );
}
