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

jest.mock('@/constants/agent', () => ({
  Operator: {
    QueritContents: 'QueritContents',
    QueritSearch: 'QueritSearch',
    Search1APICrawl: 'Search1APICrawl',
    Search1APISearch: 'Search1APISearch',
    SearchApiSearch: 'SearchApiSearch',
    SerpWizSearch: 'SerpWizSearch',
    TinyFishSearch: 'TinyFishSearch',
    OctenSearch: 'OctenSearch',
    ExaSearch: 'ExaSearch',
    AutomatioSearch: 'AutomatioSearch',
    GainflowSearch: 'GainflowSearch',
    BattleTraining: 'BattleTraining',
    SpecStreamExtract: 'SpecStreamExtract',
    SpecStreamSearch: 'SpecStreamSearch',
    ScrapeDoExtract: 'ScrapeDoExtract',
    ContextDevExtract: 'ContextDevExtract',
    AnySearchSearch: 'AnySearchSearch',
    AnySearchDiscover: 'AnySearchDiscover',
    AnySearchExtract: 'AnySearchExtract',
    OneCLIRequest: 'OneCLIRequest',
  },
}));

import { Operator } from '@/constants/agent';
import { getToolOperatorName } from './tool-name';

describe('getToolOperatorName', () => {
  it.each(['QueritSearch', 'querit_search'])(
    'maps the Querit timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.QueritSearch);
    },
  );

  it.each(['QueritContents', 'querit_contents'])(
    'maps the Querit Contents timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.QueritContents);
    },
  );

  it.each(['Search1APISearch', 'search1api_search'])(
    'maps the Search1API timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.Search1APISearch);
    },
  );

  it.each(['Search1APICrawl', 'search1api_crawl'])(
    'maps the Search1API crawl timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.Search1APICrawl);
    },
  );

  it.each(['SearchApiSearch', 'searchapi_search'])(
    'maps the SearchApi timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.SearchApiSearch);
    },
  );

  it.each(['SerpWizSearch', 'serpwiz_search', 'serpwizsearch'])(
    'maps the SerpWiz timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.SerpWizSearch);
    },
  );

  it.each(['AutomatioSearch', 'automatio_search', 'automatiosearch'])(
    'maps the Automatio timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.AutomatioSearch);
    },
  );

  it.each(['ExaSearch', 'exa_search', 'exasearch'])(
    'maps the Exa timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.ExaSearch);
    },
  );

  it.each(['GainflowSearch', 'gainflow_search', 'gainflowsearch'])(
    'maps the Gainflow timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.GainflowSearch);
    },
  );

  it.each(['BattleTraining', 'battle_training'])(
    'maps the battle.training timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.BattleTraining);
    },
  );

  it.each(['OctenSearch', 'octen_search'])(
    'maps the Octen timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.OctenSearch);
    },
  );

  it.each(['TinyFishSearch', 'tinyfish_search'])(
    'maps the TinyFish timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.TinyFishSearch);
    },
  );

  it.each(['SpecStreamSearch', 'specstream_search'])(
    'maps the SpecStream search timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.SpecStreamSearch);
    },
  );

  it.each(['ContextDevExtract', 'contextdev_extract', 'contextdevextract'])(
    'maps %s to the Context.dev extract timeline name',
    (name) =>
      expect(getToolOperatorName(name)).toBe(Operator.ContextDevExtract),
  );

  it.each(['ScrapeDoExtract', 'scrapedo_extract', 'scrapedoextract'])(
    'maps the Scrape.do extract timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.ScrapeDoExtract);
    },
  );

  it.each(['SpecStreamExtract', 'specstream_extract'])(
    'maps the SpecStream extract timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.SpecStreamExtract);
    },
  );

  it.each(['AnySearchSearch', 'anysearch_search'])(
    'maps the AnySearch timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.AnySearchSearch);
    },
  );

  it.each(['AnySearchDiscover', 'anysearch_discover'])(
    'maps the AnySearch Discover timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.AnySearchDiscover);
    },
  );

  it.each(['AnySearchExtract', 'anysearch_extract'])(
    'maps the AnySearch Extract timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.AnySearchExtract);
    },
  );

  it.each(['OneCLIRequest', 'onecli_request'])(
    'maps the OneCLI timeline name %p to its operator',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe(Operator.OneCLIRequest);
    },
  );

  it.each([undefined, null, ''])(
    'returns an empty name for the missing value %p',
    (toolName) => {
      expect(getToolOperatorName(toolName)).toBe('');
    },
  );
});
