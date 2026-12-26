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

export function useAgentToolInitialValues() {
  const { initialFormValuesMap } = useInitializeOperatorParams();

  const initializeAgentToolValues = useCallback(
    (operatorName: Operator) => {
      const initialValues = initialFormValuesMap[operatorName];

      switch (operatorName) {
        case Operator.Retrieval:
          return {
            ...omit(initialValues, 'query'),
            description: '',
          };
        case Operator.TavilySearch:
        case Operator.TavilyExtract:
          return {
            api_key: '',
          };
        case Operator.QueritSearch:
          return getQueritAgentInitialValues(initialValues);
        case Operator.QueritContents:
          return { api_key: '' };
        case Operator.ExeSQL:
          return omit(initialValues, 'sql');
        case Operator.Bing:
          return omit(initialValues, 'query');
        case Operator.YahooFinance:
          return omit(initialValues, 'stock_code');

        case Operator.Email:
          return pick(
            initialValues,
            'smtp_server',
            'smtp_port',
            'email',
            'smtp_username',
            'password',
            'sender_name',
          );

        case Operator.DuckDuckGo:
          return pick(initialValues, 'top_n', 'channel');

        case Operator.Wikipedia:
          return pick(initialValues, 'top_n', 'language');
        case Operator.Google:
          return pick(initialValues, 'api_key', 'country', 'language');
        case Operator.GoogleScholar:
          return omit(initialValues, 'query', 'outputs');
        case Operator.ArXiv:
          return pick(initialValues, 'top_n', 'sort_by');
        case Operator.PubMed:
          return pick(initialValues, 'top_n', 'email');
        case Operator.BGPT:
          return pick(initialValues, 'top_n', 'api_key', 'days_back');
        case Operator.GitHub:
          return pick(initialValues, 'top_n');
        case Operator.WenCai:
          return pick(initialValues, 'top_n', 'query_type');
        case Operator.Code:
          return {};
        case Operator.SearXNG:
          return pick(initialValues, 'searxng_url', 'top_n');
        case Operator.KeenableSearch:
          return pick(initialValues, 'api_key', 'mode', 'site', 'top_n');
        case Operator.YouComSearch:
          return pick(initialValues, 'api_key', 'freshness', 'top_n');
        case Operator.PerplexitySearch:
          return pick(
            initialValues,
            'api_key',
            'search_type',
            'search_recency_filter',
            'search_domain_filter',
            'country',
            'top_n',
          );
        case Operator.SofyaSearch:
          return pick(initialValues, 'api_key', 'search_depth', 'top_n');
        case Operator.Search1APISearch:
          return pick(
            initialValues,
            'api_key',
            'channel',
            'search_service',
            'top_n',
          );
        case Operator.Search1APICrawl:
          return { api_key: '' };
        case Operator.SearchApiSearch:
          return pick(
            initialValues,
            'api_key',
            'time_period',
            'country',
            'language',
            'top_n',
          );
        case Operator.SerpWizSearch:
          return pick(
            initialValues,
            'api_key',
            'time_period',
            'country',
            'language',
            'top_n',
          );
        case Operator.TinyFishSearch:
          return pick(
            initialValues,
            'api_key',
            'domain_type',
            'location',
            'language',
            'top_n',
          );
        case Operator.OctenSearch:
          return pick(initialValues, 'api_key', 'time_range', 'top_n');
        case Operator.ExaSearch:
          return pick(
            initialValues,
            'api_key',
            'search_type',
            'include_domains',
            'exclude_domains',
            'top_n',
          );
        case Operator.GainflowSearch:
          return pick(initialValues, 'api_key', 'freshness', 'top_n');
        case Operator.BattleTraining:
          return pick(initialValues, 'operation', 'bot_name', 'top_n');
        case Operator.SpecStreamSearch:
          return pick(initialValues, 'api_key', 'passages', 'top_n');
        case Operator.SpecStreamExtract:
          return { api_key: '' };
        case Operator.AnySearchSearch:
          return omit(initialValues, 'query', 'outputs');
        case Operator.AnySearchDiscover:
          return { api_key: '' };
        case Operator.OneCLIRequest:
          return { api_key: '', api_url: '' };
        case Operator.AnySearchExtract:
          return pick(initialValues, 'api_key');
        case Operator.Datacircle:
          return pick(initialValues, 'sort', 'top_n');

        default:
          return initialValues;
      }
    },
    [initialFormValuesMap],
  );

  return { initializeAgentToolValues };
}
