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

import type { ComponentType } from 'react';
import { Operator } from '../constant';
import { ChunkerImageForm } from '../form/chunker-image-form';
import AgentForm from '../form/agent-form';
import ArXivForm from '../form/arxiv-form';
import BeginForm from '../form/begin-form';
import BingForm from '../form/bing-form';
import CompilationForm from '../form/compilation-form';
import CategorizeForm from '../form/categorize-form';
import CodeForm from '../form/code-form';
import CrawlerForm from '../form/crawler-form';
import DataOperationsForm from '../form/data-operations-form';
import DocGeneratorForm from '../form/doc-generator-form';
import DuckDuckGoForm from '../form/duckduckgo-form';
import EmailForm from '../form/email-form';
import ExeSQLForm from '../form/exesql-form';
import ExtractorForm from '../form/extractor-form';
import GithubForm from '../form/github-form';
import GoogleForm from '../form/google-form';
import GoogleScholarForm from '../form/google-scholar-form';
import InvokeForm from '../form/invoke-form';
import IterationForm from '../form/iteration-form';
import IterationStartForm from '../form/iteration-start-from';
import KeenableForm from '../form/keenable-form';
import MemoryMessageForm from '../form/memory-message-form';
import SofyaForm from '../form/sofya-form';
import DatacircleForm from '../form/datacircle-form';
import Search1APICrawlForm from '../form/search1api-crawl-form';
import Search1APIForm from '../form/search1api-form';
import SearchApiForm from '../form/searchapi-form';
import SerpWizForm from '../form/serpwiz-form';
import OctenForm from '../form/octen-form';
import ExaForm from '../form/exa-form';
import AutomatioForm from '../form/automatio-form';
import GainflowForm from '../form/gainflow-form';
import BattleTrainingForm from '../form/battle-training-form';
import ScrapeDoExtractForm from '../form/scrapedo-extract-form';
import ContextDevExtractForm from '../form/contextdev-extract-form';
import SpecStreamExtractForm from '../form/specstream-extract-form';
import SpecStreamForm from '../form/specstream-form';
import TinyFishSearchForm from '../form/tinyfish-form';
import AnySearchExtractForm from '../form/anysearch-extract-form';
import AnySearchSearchForm from '../form/anysearch-search-form';
import YouComForm from '../form/youcom-form';
import PerplexityForm from '../form/perplexity-form';
import ListOperationsForm from '../form/list-operations-form';
import LoopForm from '../form/loop-form';
import MessageForm from '../form/message-form';
import ParserForm from '../form/parser-form';
import PubMedForm from '../form/pubmed-form';
import QueritContentsForm from '../form/querit-contents-form';
import QueritForm from '../form/querit-form';
import BGPTForm from '../form/bgpt-form';
import RetrievalForm from '../form/retrieval-form/next';
import ScoredSwitchForm from '../form/scored-switch-form';
import SearXNGForm from '../form/searxng-form';
import StringTransformForm from '../form/string-transform-form';
import SwitchForm from '../form/switch-form';
import TableChunkerForm from '../form/table-chunker-form';
import TavilyExtractForm from '../form/tavily-extract-form';
import TavilyForm from '../form/tavily-form';
import TitleChunkerForm from '../form/title-chunker-form';
import TokenChunkerForm from '../form/token-chunker-form';
import TokenizerForm from '../form/tokenizer-form';
import ToolForm from '../form/tool-form';
import UserFillUpForm from '../form/user-fill-up-form';
import VariableAggregatorForm from '../form/variable-aggregator-form';
import VariableAssignerForm from '../form/variable-assigner-form';
import WenCaiForm from '../form/wencai-form';
import WikipediaForm from '../form/wikipedia-form';
import YahooFinanceForm from '../form/yahoo-finance-form';
import type { INextOperatorForm } from '../interface';

type OperatorFormConfig = {
  component: ComponentType<INextOperatorForm>;
};

export const FormConfigMap: Partial<Record<Operator, OperatorFormConfig>> = {
  [Operator.Begin]: {
    component: BeginForm,
  },
  [Operator.Retrieval]: {
    component: RetrievalForm,
  },
  [Operator.Categorize]: {
    component: CategorizeForm,
  },
  [Operator.Message]: {
    component: MessageForm,
  },
  [Operator.Code]: {
    component: CodeForm,
  },
  [Operator.WaitingDialogue]: {
    component: CodeForm,
  },
  [Operator.Agent]: {
    component: AgentForm,
  },
  [Operator.DuckDuckGo]: {
    component: DuckDuckGoForm,
  },
  [Operator.KeenableSearch]: {
    component: KeenableForm,
  },
  [Operator.YouComSearch]: {
    component: YouComForm,
  },
  [Operator.PerplexitySearch]: {
    component: PerplexityForm,
  },
  [Operator.SofyaSearch]: {
    component: SofyaForm,
  },
  [Operator.Search1APISearch]: {
    component: Search1APIForm,
  },
  [Operator.Search1APICrawl]: {
    component: Search1APICrawlForm,
  },
  [Operator.SearchApiSearch]: {
    component: SearchApiForm,
  },
  [Operator.SerpWizSearch]: {
    component: SerpWizForm,
  },
  [Operator.OctenSearch]: {
    component: OctenForm,
  },
  [Operator.AutomatioSearch]: {
    component: AutomatioForm,
  },
  [Operator.ExaSearch]: {
    component: ExaForm,
  },
  [Operator.BattleTraining]: {
    component: BattleTrainingForm,
  },
  [Operator.GainflowSearch]: {
    component: GainflowForm,
  },
  [Operator.TinyFishSearch]: {
    component: TinyFishSearchForm,
  },
  [Operator.SpecStreamSearch]: {
    component: SpecStreamForm,
  },
  [Operator.SpecStreamExtract]: {
    component: SpecStreamExtractForm,
  },
  [Operator.ScrapeDoExtract]: {
    component: ScrapeDoExtractForm,
  },
  [Operator.ContextDevExtract]: {
    component: ContextDevExtractForm,
  },
  [Operator.AnySearchSearch]: {
    component: AnySearchSearchForm,
  },
  [Operator.AnySearchExtract]: {
    component: AnySearchExtractForm,
  },
  [Operator.Datacircle]: {
    component: DatacircleForm,
  },
  [Operator.Wikipedia]: {
    component: WikipediaForm,
  },
  [Operator.PubMed]: {
    component: PubMedForm,
  },
  [Operator.BGPT]: {
    component: BGPTForm,
  },
  [Operator.ArXiv]: {
    component: ArXivForm,
  },
  [Operator.Google]: {
    component: GoogleForm,
  },
  [Operator.Bing]: {
    component: BingForm,
  },
  [Operator.GoogleScholar]: {
    component: GoogleScholarForm,
  },
  [Operator.GitHub]: {
    component: GithubForm,
  },
  [Operator.ExeSQL]: {
    component: ExeSQLForm,
  },
  [Operator.Switch]: {
    component: SwitchForm,
  },
  [Operator.ScoredSwitch]: {
    component: ScoredSwitchForm,
  },
  [Operator.WenCai]: {
    component: WenCaiForm,
  },
  [Operator.YahooFinance]: {
    component: YahooFinanceForm,
  },
  [Operator.Crawler]: {
    component: CrawlerForm,
  },
  [Operator.Invoke]: {
    component: InvokeForm,
  },
  [Operator.SearXNG]: {
    component: SearXNGForm,
  },
  [Operator.DocGenerator]: {
    component: DocGeneratorForm,
  },
  [Operator.Note]: {
    component: () => <></>,
  },
  [Operator.Email]: {
    component: EmailForm,
  },
  [Operator.Iteration]: {
    component: IterationForm,
  },
  [Operator.IterationStart]: {
    component: IterationStartForm,
  },
  [Operator.Tool]: {
    component: ToolForm,
  },
  [Operator.TavilySearch]: {
    component: TavilyForm,
  },
  [Operator.QueritContents]: {
    component: QueritContentsForm,
  },
  [Operator.QueritSearch]: {
    component: QueritForm,
  },
  [Operator.UserFillUp]: {
    component: UserFillUpForm,
  },
  [Operator.StringTransform]: {
    component: StringTransformForm,
  },
  [Operator.TavilyExtract]: {
    component: TavilyExtractForm,
  },
  [Operator.Placeholder]: {
    component: () => <></>,
  },
  // pipeline
  [Operator.File]: {
    component: () => <></>,
  },
  [Operator.Parser]: {
    component: ParserForm,
  },
  [Operator.Tokenizer]: {
    component: TokenizerForm,
  },
  [Operator.GroupTitleChunker]: { component: ChunkerImageForm },
  [Operator.HierarchyTitleChunker]: { component: ChunkerImageForm },
  [Operator.QAChunker]: { component: ChunkerImageForm },
  [Operator.OneChunker]: { component: ChunkerImageForm },
  [Operator.PageChunker]: { component: ChunkerImageForm },
  [Operator.GeneralChunker]: {
    component: (props: INextOperatorForm) => (
      <TokenChunkerForm {...props} isGeneralChunker />
    ),
  },
  [Operator.TokenChunker]: {
    component: TokenChunkerForm,
  },
  [Operator.TitleChunker]: {
    component: TitleChunkerForm,
  },
  [Operator.ManualChunker]: {
    component: (props: INextOperatorForm) => (
      <TitleChunkerForm {...props} pinMethodGroup />
    ),
  },
  [Operator.TableChunker]: {
    component: TableChunkerForm,
  },
  [Operator.Extractor]: {
    component: ExtractorForm,
  },
  [Operator.Compiler]: {
    component: CompilationForm,
  },
  [Operator.MemoryMessage]: {
    component: MemoryMessageForm,
  },
  [Operator.DataOperations]: {
    component: DataOperationsForm,
  },
  [Operator.ListOperations]: {
    component: ListOperationsForm,
  },
  [Operator.VariableAssigner]: {
    component: VariableAssignerForm,
  },
  [Operator.VariableAggregator]: {
    component: VariableAggregatorForm,
  },
  [Operator.Loop]: {
    component: LoopForm,
  },
  [Operator.ExitLoop]: {
    component: () => <></>,
  },
  [Operator.LoopStart]: {
    component: () => <></>,
  },
  [Operator.ExcelProcessor]: {
    component: () => <></>,
  },
};
