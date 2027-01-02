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

import { Operator } from '../../constant';
import ArXivForm from './arxiv-form';
import BingForm from './bing-form';
import CrawlerForm from './crawler-form';
import DuckDuckGoForm from './duckduckgo-form';
import EmailForm from './email-form';
import ExeSQLForm from './exesql-form';
import GithubForm from './github-form';
import GoogleForm from './google-form';
import GoogleScholarForm from './google-scholar-form';
import KeenableForm from './keenable-form';
import SofyaForm from './sofya-form';
import DatacircleForm from './datacircle-form';
import Search1APIForm from './search1api-form';
import SearchApiForm from './searchapi-form';
import AutomatioForm from './automatio-form';
import SerpWizForm from './serpwiz-form';
import OctenForm from './octen-form';
import ExaForm from './exa-form';
import GainflowForm from './gainflow-form';
import ScrapeDoExtractForm from './scrapedo-extract-form';
import ContextDevExtractForm from './contextdev-extract-form';
import BattleTrainingForm from './battle-training-form';
import SpecStreamForm from './specstream-form';
import TinyFishSearchForm from './tinyfish-form';
import AnySearchDiscoverForm from './anysearch-discover-form';
import AnySearchExtractForm from './anysearch-extract-form';
import AnySearchSearchForm from './anysearch-search-form';
import OneCLIRequestForm from './onecli-form';
import YouComForm from './youcom-form';
import PerplexityForm from './perplexity-form';
import PubMedForm from './pubmed-form';
import QueritForm from './querit-form';
import BGPTForm from './bgpt-form';
import RetrievalForm from './retrieval-form';
import SearXNGForm from './searxng-form';
import ApiKeyToolForm from './tavily-form';
import WenCaiForm from './wencai-form';
import WikipediaForm from './wikipedia-form';
import YahooFinanceForm from './yahoo-finance-form';

export const ToolFormConfigMap = {
  [Operator.Retrieval]: RetrievalForm,
  [Operator.Code]: () => <div></div>,
  [Operator.DuckDuckGo]: DuckDuckGoForm,
  [Operator.Wikipedia]: WikipediaForm,
  [Operator.PubMed]: PubMedForm,
  [Operator.BGPT]: BGPTForm,
  [Operator.ArXiv]: ArXivForm,
  [Operator.Google]: GoogleForm,
  [Operator.Bing]: BingForm,
  [Operator.GoogleScholar]: GoogleScholarForm,
  [Operator.GitHub]: GithubForm,
  [Operator.ExeSQL]: ExeSQLForm,
  [Operator.YahooFinance]: YahooFinanceForm,
  [Operator.Crawler]: CrawlerForm,
  [Operator.Email]: EmailForm,
  [Operator.TavilySearch]: ApiKeyToolForm,
  [Operator.TavilyExtract]: ApiKeyToolForm,
  [Operator.QueritContents]: ApiKeyToolForm,
  [Operator.QueritSearch]: QueritForm,
  [Operator.WenCai]: WenCaiForm,
  [Operator.SearXNG]: SearXNGForm,
  [Operator.KeenableSearch]: KeenableForm,
  [Operator.YouComSearch]: YouComForm,
  [Operator.PerplexitySearch]: PerplexityForm,
  [Operator.SofyaSearch]: SofyaForm,
  [Operator.Search1APISearch]: Search1APIForm,
  [Operator.Search1APICrawl]: ApiKeyToolForm,
  [Operator.SearchApiSearch]: SearchApiForm,
  [Operator.SerpWizSearch]: SerpWizForm,
  [Operator.AutomatioSearch]: AutomatioForm,
  [Operator.TinyFishSearch]: TinyFishSearchForm,
  [Operator.OctenSearch]: OctenForm,
  [Operator.ExaSearch]: ExaForm,
  [Operator.GainflowSearch]: GainflowForm,
  [Operator.BattleTraining]: BattleTrainingForm,
  [Operator.SpecStreamSearch]: SpecStreamForm,
  [Operator.SpecStreamExtract]: ApiKeyToolForm,
  [Operator.ScrapeDoExtract]: ScrapeDoExtractForm,
  [Operator.ContextDevExtract]: ContextDevExtractForm,
  [Operator.AnySearchSearch]: AnySearchSearchForm,
  [Operator.AnySearchDiscover]: AnySearchDiscoverForm,
  [Operator.OneCLIRequest]: OneCLIRequestForm,
  [Operator.AnySearchExtract]: AnySearchExtractForm,
  [Operator.Datacircle]: DatacircleForm,
};
