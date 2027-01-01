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
import { isExaOperator, isExaToolRecord } from '../exa-tool-name';
import { isGainflowOperator } from '../gainflow-tool-name';
import { isOctenOperator } from '../octen-tool-name';
import { isOneCLIOperator, isOneCLIToolRecord } from '../onecli-tool-name';
import {
  embeddedToolName,
  isPerplexityOperator,
} from '../perplexity-tool-name';
import {
  isScrapeDoOperator,
  isScrapeDoToolRecord,
} from '../scrapedo-tool-name';
import { isSerpWizOperator } from '../serpwiz-tool-name';
import { isTinyFishOperator } from '../tinyfish-tool-name';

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
    isExaOperator(value) ||
    isGainflowOperator(value) ||
    isOctenOperator(value) ||
    isScrapeDoOperator(value) ||
    isSerpWizOperator(value) ||
    isTinyFishOperator(value) ||
    isOneCLIOperator(value)
  );
}

// The run falls back to a tool's function name, so a record without a known
// component can still be one of these tools.
export function isApiKeyRequiredTool(tool: unknown): boolean {
  return (
    isApiKeyRequiredOperator(embeddedToolName(tool)) ||
    isAutomatioToolRecord(tool) ||
    isExaToolRecord(tool) ||
    isOneCLIToolRecord(tool) ||
    isScrapeDoToolRecord(tool)
  );
}

// The tool constructors trim the key, so whitespace alone is a missing key.
export function isBlankApiKey(value: unknown): boolean {
  return typeof value !== 'string' || !value.trim();
}
