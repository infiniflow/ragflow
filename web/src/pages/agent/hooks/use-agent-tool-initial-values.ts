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

import { omit, pick } from 'lodash';
import { useCallback } from 'react';
import { Operator } from '../constant';
import { getQueritAgentInitialValues } from './querit-agent-initial-values';
import { useInitializeOperatorParams } from './use-add-node';

const GoogleSearchToolFields = [
  'api_key',
  'time_period',
  'country',
  'language',
  'top_n',
] as const;

const ToolPickFields: Partial<Record<Operator, readonly string[]>> = {
  [Operator.Email]: [
    'smtp_server',
    'smtp_port',
    'email',
    'smtp_username',
    'password',
    'sender_name',
  ],
  [Operator.DuckDuckGo]: ['top_n', 'channel'],
  [Operator.Wikipedia]: ['top_n', 'language'],
  [Operator.Google]: ['api_key', 'country', 'language'],
  [Operator.ArXiv]: ['top_n', 'sort_by'],
  [Operator.PubMed]: ['top_n', 'email'],
  [Operator.BGPT]: ['top_n', 'api_key', 'days_back'],
  [Operator.GitHub]: ['top_n'],
  [Operator.WenCai]: ['top_n', 'query_type'],
  [Operator.SearXNG]: ['searxng_url', 'top_n'],
  [Operator.KeenableSearch]: ['api_key', 'mode', 'site', 'top_n'],
  [Operator.YouComSearch]: ['api_key', 'freshness', 'top_n'],
  [Operator.PerplexitySearch]: [
    'api_key',
    'search_type',
    'search_recency_filter',
    'search_domain_filter',
    'country',
    'top_n',
  ],
  [Operator.SofyaSearch]: ['api_key', 'search_depth', 'top_n'],
  [Operator.Search1APISearch]: [
    'api_key',
    'channel',
    'search_service',
    'top_n',
  ],
  [Operator.SearchApiSearch]: GoogleSearchToolFields,
  [Operator.SerpWizSearch]: GoogleSearchToolFields,
  [Operator.AutomatioSearch]: ['api_key', 'country', 'language', 'top_n'],
  [Operator.TinyFishSearch]: [
    'api_key',
    'domain_type',
    'location',
    'language',
    'top_n',
  ],
  [Operator.OctenSearch]: ['api_key', 'time_range', 'top_n'],
  [Operator.ExaSearch]: [
    'api_key',
    'search_type',
    'include_domains',
    'exclude_domains',
    'top_n',
  ],
  [Operator.GainflowSearch]: ['api_key', 'freshness', 'top_n'],
  [Operator.BattleTraining]: ['operation', 'bot_name', 'top_n'],
  [Operator.Famulor]: [
    'api_key',
    'operation',
    'id',
    'lead_id',
    'assistant_id',
    'to_number',
    'search',
    'top_n',
    'allow_write_actions',
  ],
  [Operator.SpecStreamSearch]: ['api_key', 'passages', 'top_n'],
  [Operator.ScrapeDoExtract]: ['api_key', 'render', 'super'],
  [Operator.AnySearchExtract]: ['api_key'],
  [Operator.Datacircle]: ['sort', 'top_n'],
};

const ToolOmitFields: Partial<Record<Operator, readonly string[]>> = {
  [Operator.ExeSQL]: ['sql'],
  [Operator.Bing]: ['query'],
  [Operator.YahooFinance]: ['stock_code'],
  [Operator.GoogleScholar]: ['query', 'outputs'],
  [Operator.AnySearchSearch]: ['query', 'outputs'],
};

const ToolStaticInitializers: Partial<
  Record<Operator, () => Record<string, any>>
> = {
  [Operator.TavilySearch]: () => ({ api_key: '' }),
  [Operator.TavilyExtract]: () => ({ api_key: '' }),
  [Operator.QueritContents]: () => ({ api_key: '' }),
  [Operator.Search1APICrawl]: () => ({ api_key: '' }),
  [Operator.SpecStreamExtract]: () => ({ api_key: '' }),
  [Operator.AnySearchDiscover]: () => ({ api_key: '' }),
  [Operator.OneCLIRequest]: () => ({ api_key: '', api_url: '' }),
  [Operator.Code]: () => ({}),
};

const ToolCustomInitializers: Partial<
  Record<Operator, (initialValues: Record<string, any>) => Record<string, any>>
> = {
  [Operator.Retrieval]: (initialValues) => ({
    ...omit(initialValues, 'query'),
    description: '',
  }),
  [Operator.QueritSearch]: getQueritAgentInitialValues,
};

export function useAgentToolInitialValues() {
  const { initialFormValuesMap } = useInitializeOperatorParams();

  const initializeAgentToolValues = useCallback(
    (operatorName: Operator) => {
      const initialValues = initialFormValuesMap[operatorName];
      const custom = ToolCustomInitializers[operatorName];
      if (custom) {
        return custom(initialValues);
      }
      const staticInit = ToolStaticInitializers[operatorName];
      if (staticInit) {
        return staticInit();
      }
      const pickFields = ToolPickFields[operatorName];
      if (pickFields) {
        return pick(initialValues, ...pickFields);
      }
      const omitFields = ToolOmitFields[operatorName];
      if (omitFields) {
        return omit(initialValues, ...omitFields);
      }
      return initialValues;
    },
    [initialFormValuesMap],
  );

  return { initializeAgentToolValues };
}
