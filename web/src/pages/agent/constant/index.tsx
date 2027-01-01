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

import {
  initialKeywordsSimilarityWeightValue,
  initialSimilarityThresholdValue,
} from '@/components/similarity-slider';
import {
  AgentGlobals,
  AgentGlobalsSysQueryWithBrace,
  CodeTemplateStrMap,
  ComparisonOperator,
  JsonSchemaDataType,
  Operator,
  ProgrammingLanguage,
  RetrievalFrom,
  SwitchLogicOperator,
  SwitchOperatorOptions,
  initialLlmBaseValues,
} from '@/constants/agent';
import {
  ScoredSwitchDefaultMarginThreshold,
  ScoredSwitchDefaultMinTopScore,
} from '../scored-switch';
export {
  AgentDialogueMode,
  AgentStructuredOutputField,
  BeginId,
  JsonSchemaDataType,
  Operator,
  initialBeginValues,
} from '@/constants/agent';

export * from './pipeline';

import { DocGeneratorOutputFormat } from './doc-generator';

import { ModelVariableType } from '@/constants/knowledge';
import { t } from 'i18next';
import {
  buildDefaultCodeOutput,
  serializeCodeOutputContract,
} from '../form/code-form/utils';

// DuckDuckGo's channel options
export enum Channel {
  Text = 'text',
  News = 'news',
}

export enum PromptRole {
  User = 'user',
  Assistant = 'assistant',
}

import {
  Braces,
  CloudUpload,
  ListOrdered,
  OptionIcon,
  TextCursorInput,
  ToggleLeft,
  WrapText,
} from 'lucide-react';

export const CommonOperatorList = Object.values(Operator).filter(
  (x) => x !== Operator.Note,
);

export const AgentOperatorList = [
  Operator.Retrieval,
  Operator.Categorize,
  Operator.ScoredSwitch,
  Operator.Message,
  Operator.Switch,
  Operator.Iteration,
  Operator.WaitingDialogue,
  Operator.Note,
  Operator.Agent,
];

export const SearchToolOperators = [
  Operator.TavilySearch,
  Operator.TavilyExtract,
  Operator.QueritContents,
  Operator.QueritSearch,
  Operator.Google,
  Operator.DuckDuckGo,
  Operator.Wikipedia,
  Operator.SearXNG,
  Operator.KeenableSearch,
  Operator.YouComSearch,
  Operator.SofyaSearch,
  Operator.Search1APISearch,
  Operator.Search1APICrawl,
  Operator.SearchApiSearch,
  Operator.SerpWizSearch,
  Operator.TinyFishSearch,
  Operator.OctenSearch,
  Operator.ExaSearch,
  Operator.AutomatioSearch,
  Operator.GainflowSearch,
  Operator.BattleTraining,
  Operator.SpecStreamSearch,
  Operator.SpecStreamExtract,
  Operator.ScrapeDoExtract,
  Operator.AnySearchSearch,
  Operator.AnySearchDiscover,
  Operator.AnySearchExtract,
  Operator.Datacircle,
  Operator.YahooFinance,
  Operator.PubMed,
  Operator.BGPT,
  Operator.GoogleScholar,
  Operator.ArXiv,
  Operator.WenCai,
];

export const CanvasToolOperators = [
  ...SearchToolOperators.filter((x) => x !== Operator.AnySearchDiscover),
  Operator.Famulor,
  Operator.PerplexitySearch,
  Operator.ExeSQL,
  Operator.Email,
  Operator.GitHub,
  Operator.Invoke,
  Operator.DocGenerator,
];

export const DataOperationsOperatorOptions = [
  ComparisonOperator.Equal,
  ComparisonOperator.NotEqual,
  ComparisonOperator.Contains,
  ComparisonOperator.StartWith,
  ComparisonOperator.EndWith,
];

export const SwitchElseTo = 'end_cpn_ids';

export const initialRetrievalValues = {
  query: AgentGlobalsSysQueryWithBrace,
  top_n: 8,
  rerank_candidates_count: 64,
  dataset_ids: [],
  // Both bindings default to an empty array rather than being absent: the
  // checklist treats a missing key as unbound, and without a default an
  // unbound node would never be written back with the key.
  memory_ids: [],
  rerank_id: '',
  ...initialSimilarityThresholdValue,
  ...initialKeywordsSimilarityWeightValue,
  cross_languages: [],
  highlight: false,
  retrieval_from: RetrievalFrom.Dataset,
  outputs: {
    formalized_content: {
      type: 'string',
      value: '',
    },
    json: {
      type: 'Array<Object>',
      value: [],
    },
  },
};

export const initialRelevantValues = {
  ...initialLlmBaseValues,
};

export const initialScoredSwitchValues = {
  query: AgentGlobals.SysQuery,
  image: '',
  instructions: '',
  request_format: 'content_parts',
  field_mode: false,
  reference_date: '',
  include_quantiles: false,
  return_state_text: false,
  escalate_enabled: true,
  margin_threshold: ScoredSwitchDefaultMarginThreshold,
  min_top_score: ScoredSwitchDefaultMinTopScore,
  items: [] as Array<{ name: string; description: string; uuid: string }>,
  tasks: [] as Array<{
    id: string;
    type: 'noul' | 'score' | 'box';
    instructions: string;
    true_text?: string;
    false_text?: string;
    levels?: string[];
  }>,
  outputs: {
    chosen_id: { type: 'string' },
    chosen_label: { type: 'string' },
    scores: { type: 'object' },
    margin: { type: 'number' },
    escalated: { type: 'boolean' },
    selected_handle: { type: 'string' },
    confidence: { type: 'number' },
    raw: { type: 'string' },
    answers: { type: 'object' },
    usage: { type: 'object' },
    state_text: { type: 'string' },
  },
};

export const initialCategorizeValues = {
  ...initialLlmBaseValues,
  query: AgentGlobals.SysQuery,
  parameter: ModelVariableType.Precise,
  message_history_window_size: 1,
  items: [],
  outputs: {
    category_name: {
      type: 'string',
    },
  },
};

export const initialMessageValues = {
  content: [''],
};

export const initialExcelProcessorValues = {
  input_files: [],
  operation: 'read',
  sheet_selection: 'all',
  merge_strategy: 'concat',
  join_on: '',
  transform_data: '',
  output_format: 'xlsx',
  output_filename: 'output',
  outputs: {
    data: {
      type: 'object',
      value: {},
    },
    summary: {
      type: 'string',
      value: '',
    },
    markdown: {
      type: 'string',
      value: '',
    },
  },
};

export const initialDuckValues = {
  top_n: 10,
  channel: Channel.Text,
  query: AgentGlobals.SysQuery,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialSearXNGValues = {
  top_n: '10',
  searxng_url: '',
  query: AgentGlobals.SysQuery,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export enum KeenableMode {
  Pro = 'pro',
  Realtime = 'realtime',
}

export enum YouComFreshness {
  Any = 'any',
  Day = 'day',
  Week = 'week',
  Month = 'month',
  Year = 'year',
}

export const initialYouComValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  freshness: YouComFreshness.Any,
  top_n: 10,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export enum PerplexitySearchType {
  Web = 'web',
  Fast = 'fast',
}

export enum PerplexityRecency {
  Any = 'any',
  Hour = 'hour',
  Day = 'day',
  Week = 'week',
  Month = 'month',
  Year = 'year',
}

export const initialPerplexityValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  search_type: PerplexitySearchType.Web,
  search_recency_filter: PerplexityRecency.Any,
  search_domain_filter: '',
  country: '',
  top_n: 10,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export enum SofyaSearchDepth {
  Basic = 'basic',
  Snippets = 'snippets',
}

export const initialSofyaValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  search_depth: SofyaSearchDepth.Basic,
  top_n: 10,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export enum Search1APIChannel {
  General = 'general',
  News = 'news',
}

// Search services each Search1API channel accepts. The agent may pick any of
// them at call time; the node value is only the default.
export const Search1APIServices: Record<Search1APIChannel, string[]> = {
  [Search1APIChannel.General]: [
    'google',
    'bing',
    'bingcn',
    'duckduckgo',
    'yahoo',
    'yandex',
    'youtube',
    'x',
    'reddit',
    'github',
    'arxiv',
    'wechat',
    'bilibili',
    'imdb',
    'wikipedia',
    'baidu',
    '360',
    'quark',
  ],
  [Search1APIChannel.News]: [
    'google',
    'bing',
    'duckduckgo',
    'yahoo',
    'hackernews',
    'reuters',
  ],
};

export const initialSearch1APISearchValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  channel: Search1APIChannel.General,
  search_service: 'google',
  top_n: 10,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialSearch1APICrawlValues = {
  api_key: '',
  url: '',
  outputs: {
    json: {
      value: {},
      type: 'object',
    },
  },
};

export enum SearchApiTimePeriod {
  Any = 'any',
  LastHour = 'last_hour',
  LastDay = 'last_day',
  LastWeek = 'last_week',
  LastMonth = 'last_month',
  LastYear = 'last_year',
}

function createGoogleSearchInitialValues() {
  return {
    api_key: '',
    query: AgentGlobals.SysQuery,
    time_period: SearchApiTimePeriod.Any,
    country: 'us',
    language: 'en',
    top_n: 10,
    outputs: {
      formalized_content: {
        value: '',
        type: 'string',
      },
      json: {
        value: [],
        type: 'Array<Object>',
      },
    },
  };
}

export const initialSearchApiValues = createGoogleSearchInitialValues();

export const initialSerpWizSearchValues = createGoogleSearchInitialValues();

export const initialAutomatioSearchValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  country: '',
  language: '',
  top_n: 10,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export enum OctenTimeRange {
  Any = 'any',
  Day = 'day',
  Week = 'week',
  Month = 'month',
  Year = 'year',
}

export const initialOctenSearchValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  time_range: OctenTimeRange.Any,
  top_n: 5,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export enum BattleTrainingOperation {
  Ladder = 'ladder',
  Bot = 'bot',
  Matches = 'matches',
  Live = 'live',
}

export const initialBattleTrainingValues = {
  query: AgentGlobals.SysQuery,
  operation: BattleTrainingOperation.Ladder,
  bot_name: '',
  top_n: 20,
  outputs: {
    formalized_content: { value: '', type: 'string' },
    json: { value: {}, type: 'object' },
  },
};

export enum FamulorOperation {
  ListOperations = 'list_operations',
  GetAccount = 'get_account',
  GetBalance = 'get_balance',
  ListAssistants = 'list_assistants',
  GetAssistant = 'get_assistant',
  ListCalls = 'list_calls',
  GetCall = 'get_call',
  ListCampaigns = 'list_campaigns',
  GetCampaign = 'get_campaign',
  ListCampaignLeads = 'list_campaign_leads',
  GetCampaignLead = 'get_campaign_lead',
  ListLeads = 'list_leads',
  ListPhoneNumbers = 'list_phone_numbers',
  GetPhoneNumber = 'get_phone_number',
  ListKnowledgeBases = 'list_knowledge_bases',
  GetKnowledgeBase = 'get_knowledge_base',
  ListVoices = 'list_voices',
  ListHistory = 'list_history',
  CreateLead = 'create_lead',
  AddCampaignLeads = 'add_campaign_leads',
  UpdateCampaignLead = 'update_campaign_lead',
  CreateCall = 'create_call',
}

// Lead writes need payload fields only the Agent's model supplies.
export const FamulorAgentOnlyOperations: FamulorOperation[] = [
  FamulorOperation.CreateLead,
  FamulorOperation.AddCampaignLeads,
  FamulorOperation.UpdateCampaignLead,
];

export const initialFamulorValues = {
  api_key: '',
  operation: FamulorOperation.ListOperations,
  id: '',
  lead_id: '',
  assistant_id: '',
  to_number: '',
  search: '',
  top_n: 20,
  allow_write_actions: false,
  outputs: {
    formalized_content: { value: '', type: 'string' },
    json: { value: {}, type: 'object' },
  },
};

export enum GainflowFreshness {
  Any = 'any',
  Day = 'day',
  Week = 'week',
  Month = 'month',
  Year = 'year',
}

export const initialGainflowSearchValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  freshness: GainflowFreshness.Any,
  top_n: 5,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export enum ExaSearchType {
  Auto = 'auto',
  Lite = 'lite',
}

export const initialExaSearchValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  search_type: ExaSearchType.Auto,
  include_domains: [] as string[],
  exclude_domains: [] as string[],
  top_n: 10,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export enum TinyFishDomainType {
  Web = 'web',
  News = 'news',
  ResearchPaper = 'research_paper',
}

export const initialTinyFishSearchValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  domain_type: TinyFishDomainType.Web,
  location: '',
  language: '',
  top_n: 10,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialSpecStreamSearchValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  passages: false,
  top_n: 10,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialSpecStreamExtractValues = {
  api_key: '',
  url: '',
  outputs: {
    json: {
      value: {},
      type: 'object',
    },
  },
};

export const initialScrapeDoExtractValues = {
  api_key: '',
  url: '',
  render: false,
  super: false,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: {},
      type: 'object',
    },
  },
};

export enum AnySearchZone {
  Intl = 'intl',
  Cn = 'cn',
}

export const initialAnySearchSearchValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  top_n: 10,
  zone: '',
  language: '',
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialAnySearchExtractValues = {
  api_key: '',
  url: '',
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: {},
      type: 'object',
    },
  },
};

export enum DatacircleSort {
  Score = 'score',
  Price = 'price',
  Provider = 'provider',
}

// Datacircle's API is open and takes no key. With no API and no query the node
// lists every API with its best plan; the query matches provider and plan names.
export const initialDatacircleValues = {
  query: AgentGlobals.SysQuery,
  api: '',
  sort: DatacircleSort.Score,
  top_n: 10,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialKeenableValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  mode: KeenableMode.Pro,
  site: '',
  top_n: 10,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialWikipediaValues = {
  top_n: 10,
  language: 'en',
  query: AgentGlobals.SysQuery,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
  },
};

export const initialPubMedValues = {
  top_n: 12,
  email: '',
  query: AgentGlobals.SysQuery,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
  },
};

export const initialBGPTValues = {
  top_n: 10,
  api_key: '',
  days_back: '',
  query: AgentGlobals.SysQuery,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialArXivValues = {
  top_n: 12,
  sort_by: 'relevance',
  query: AgentGlobals.SysQuery,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
  },
};

export const initialGoogleValues = {
  q: AgentGlobals.SysQuery,
  start: 0,
  num: 12,
  api_key: '',
  country: 'us',
  language: 'en',
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialBingValues = {
  top_n: 10,
  channel: 'Webpages',
  api_key:
    'YOUR_API_KEY (obtained from https://www.microsoft.com/en-us/bing/apis/bing-web-search-api)',
  country: 'CH',
  language: 'en',
  query: '',
};

export const initialGoogleScholarValues = {
  top_n: 12,
  sort_by: 'relevance',
  patents: true,
  query: AgentGlobals.SysQuery,
  year_low: undefined,
  year_high: undefined,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialGithubValues = {
  top_n: 5,
  query: AgentGlobals.SysQuery,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialExeSqlValues = {
  sql: '',
  db_type: 'mysql',
  database: '',
  username: '',
  host: '',
  port: 3306,
  password: '',
  max_records: 1024,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialSwitchValues = {
  conditions: [
    {
      logical_operator: SwitchLogicOperator.And,
      items: [
        {
          operator: SwitchOperatorOptions[0].value,
        },
      ],
      to: [],
    },
  ],
  [SwitchElseTo]: [],
};

export const initialWenCaiValues = {
  top_n: 20,
  query_type: 'stock',
  query: AgentGlobals.SysQuery,
  outputs: {
    report: {
      value: '',
      type: 'string',
    },
  },
};

export const initialYahooFinanceValues = {
  stock_code: '',
  info: true,
  history: false,
  financials: false,
  balance_sheet: false,
  cash_flow_statement: false,
  news: true,
  outputs: {
    report: {
      value: '',
      type: 'string',
    },
  },
};

export const initialNoteValues = {
  text: '',
};

export const initialCrawlerValues = {
  extract_type: 'markdown',
  query: '',
};

export const initialInvokeValues = {
  url: '',
  method: 'GET',
  timeout: 60,
  headers: `{
  "Accept": "*/*",
  "Cache-Control": "no-cache",
  "Connection": "keep-alive"
}`,
  proxy: '',
  clean_html: false,
  variables: [],
  outputs: {
    result: {
      value: '',
      type: 'string',
    },
  },
};

export const initialTemplateValues = {
  content: '',
  parameters: [],
};

export const initialEmailValues = {
  smtp_server: '',
  smtp_port: 465,
  email: '',
  smtp_username: '',
  password: '',
  sender_name: '',
  to_email: '',
  cc_email: '',
  subject: '',
  content: '',
  outputs: {
    success: {
      value: true,
      type: 'boolean',
    },
  },
};

export const initialIterationValues = {
  items_ref: '',
  max_concurrency: 0,
  outputs: {},
};

export const initialIterationStartValues = {
  outputs: {
    item: {
      type: 'unknown',
    },
    index: {
      type: 'integer',
    },
  },
};

export const initialCodeValues = {
  lang: ProgrammingLanguage.Python,
  script: CodeTemplateStrMap[ProgrammingLanguage.Python],
  arguments: {
    arg1: '',
    arg2: '',
  },
  outputs: serializeCodeOutputContract(buildDefaultCodeOutput()),
};

export const initialWaitingDialogueValues = {};

export const initialAgentValues = {
  ...initialLlmBaseValues,
  description: '',
  user_prompt: '',
  sys_prompt: t('flow.sysPromptDefaultValue'),
  prompts: [{ role: PromptRole.User, content: `{${AgentGlobals.SysQuery}}` }],
  message_history_window_size: 12,
  max_retries: 3,
  delay_after_error: 1,
  visual_files_var: '',
  max_rounds: 1,
  exception_method: '',
  exception_goto: [],
  exception_default_value: '',
  tools: [],
  mcp: [],
  tool_timeout: 10,
  cite: true,
  showStructuredOutput: false,
  outputs: {
    content: {
      type: 'string',
      value: '',
    },
    // [AgentStructuredOutputField]: {},
  },
};

export const initialUserFillUpValues = {
  enable_tips: true,
  tips: '',
  inputs: [],
  outputs: {},
};

export enum StringTransformMethod {
  Merge = 'merge',
  Split = 'split',
}

export enum StringTransformDelimiter {
  Comma = ',',
  Semicolon = ';',
  Period = '.',
  LineBreak = '\n',
  Tab = '\t',
  Space = ' ',
}

export const initialStringTransformValues = {
  method: StringTransformMethod.Merge,
  split_ref: '',
  script: '',
  delimiters: [StringTransformDelimiter.Comma],
  outputs: {
    result: {
      type: 'string',
    },
  },
};

export enum TavilySearchDepth {
  Basic = 'basic',
  Advanced = 'advanced',
}

export enum TavilyTopic {
  News = 'news',
  General = 'general',
}

export const initialTavilyValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  search_depth: TavilySearchDepth.Basic,
  topic: TavilyTopic.General,
  max_results: 5,
  days: 7,
  include_answer: false,
  include_raw_content: true,
  include_images: false,
  include_image_descriptions: false,
  include_domains: [],
  exclude_domains: [],
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialQueritValues = {
  api_key: '',
  query: AgentGlobals.SysQuery,
  count: undefined,
  chunks_per_doc: undefined,
  site_include: [],
  site_exclude: [],
  time_range: '',
  country_include: [],
  language_include: [],
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: {},
      type: 'object',
    },
  },
};

export enum QueritContentFormat {
  Text = 'text',
  Markdown = 'markdown',
  Html = 'html',
}

export const initialQueritContentsValues = {
  api_key: '',
  urls: '',
  format: QueritContentFormat.Markdown,
  crawl_timeout: 10,
  extras_meta: false,
  outputs: {
    json: {
      value: {},
      type: 'object',
    },
  },
};

export enum TavilyExtractDepth {
  Basic = 'basic',
  Advanced = 'advanced',
}

export enum TavilyExtractFormat {
  Text = 'text',
  Markdown = 'markdown',
}

export const initialTavilyExtractValues = {
  urls: '',
  extract_depth: TavilyExtractDepth.Basic,
  format: TavilyExtractFormat.Markdown,
  outputs: {
    formalized_content: {
      value: '',
      type: 'string',
    },
    json: {
      value: [],
      type: 'Array<Object>',
    },
  },
};

export const initialPlaceholderValues = {
  // Placeholder node doesn't need any specific form values
  // It's just a visual placeholder
};

export enum Operations {
  SelectKeys = 'select_keys',
  LiteralEval = 'literal_eval',
  Combine = 'combine',
  FilterValues = 'filter_values',
  AppendOrUpdate = 'append_or_update',
  RemoveKeys = 'remove_keys',
  RenameKeys = 'rename_keys',
}

export const initialDataOperationsValues = {
  query: [],
  operations: Operations.SelectKeys,
  outputs: {
    result: {
      type: 'Array<Object>',
    },
  },
};
export enum SortMethod {
  Asc = 'asc',
  Desc = 'desc',
}

export enum ListOperations {
  Nth = 'nth',
  Head = 'head',
  Tail = 'tail',
  Filter = 'filter',
  Sort = 'sort',
  DropDuplicates = 'drop_duplicates',
}

export const initialListOperationsValues = {
  query: '',
  operations: ListOperations.Nth,
  strict: false,
  outputs: {
    // result: {
    //   type: 'Array<?>',
    // },
    // first: {
    //   type: '?',
    // },
    // last: {
    //   type: '?',
    // },
  },
};

export const initialVariableAssignerValues = {};

export const initialVariableAggregatorValues = { outputs: {}, groups: [] };

export const initialLoopValues = {
  loop_variables: [],
  loop_termination_condition: [],
  maximum_loop_count: 10,
  outputs: {},
};

export const CategorizeAnchorPointPositions = [
  { top: 1, right: 34 },
  { top: 8, right: 18 },
  { top: 15, right: 10 },
  { top: 24, right: 4 },
  { top: 31, right: 1 },
  { top: 38, right: -2 },
  { top: 62, right: -2 }, //bottom
  { top: 71, right: 1 },
  { top: 79, right: 6 },
  { top: 86, right: 12 },
  { top: 91, right: 20 },
  { top: 98, right: 34 },
];

// key is the source of the edge, value is the target of the edge
// no connection lines are allowed between key and value
export const RestrictedUpstreamMap = {
  [Operator.Begin]: [Operator.Begin],
  [Operator.Categorize]: [Operator.Begin],
  [Operator.ScoredSwitch]: [Operator.Begin],
  [Operator.Retrieval]: [Operator.Begin, Operator.Retrieval],
  [Operator.Message]: [Operator.Begin, Operator.Message, Operator.Categorize],
  [Operator.DuckDuckGo]: [Operator.Begin, Operator.Retrieval],
  [Operator.Wikipedia]: [Operator.Begin, Operator.Retrieval],
  [Operator.PubMed]: [Operator.Begin, Operator.Retrieval],
  [Operator.BGPT]: [Operator.Begin, Operator.Retrieval],
  [Operator.ArXiv]: [Operator.Begin, Operator.Retrieval],
  [Operator.Google]: [Operator.Begin, Operator.Retrieval],
  [Operator.Bing]: [Operator.Begin, Operator.Retrieval],
  [Operator.GoogleScholar]: [Operator.Begin, Operator.Retrieval],
  [Operator.GitHub]: [Operator.Begin, Operator.Retrieval],
  [Operator.SearXNG]: [Operator.Begin, Operator.Retrieval],
  [Operator.KeenableSearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.YouComSearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.PerplexitySearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.SofyaSearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.Search1APISearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.Search1APICrawl]: [Operator.Begin],
  [Operator.SearchApiSearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.SerpWizSearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.TinyFishSearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.OctenSearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.ExaSearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.AutomatioSearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.GainflowSearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.BattleTraining]: [Operator.Begin, Operator.Retrieval],
  [Operator.Famulor]: [Operator.Begin, Operator.Retrieval],
  [Operator.SpecStreamSearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.SpecStreamExtract]: [Operator.Begin],
  [Operator.ScrapeDoExtract]: [Operator.Begin],
  [Operator.AnySearchSearch]: [Operator.Begin, Operator.Retrieval],
  [Operator.AnySearchExtract]: [Operator.Begin],
  [Operator.Datacircle]: [Operator.Begin, Operator.Retrieval],
  [Operator.ExeSQL]: [Operator.Begin],
  [Operator.Switch]: [Operator.Begin],
  [Operator.WenCai]: [Operator.Begin],
  [Operator.YahooFinance]: [Operator.Begin],
  [Operator.Crawler]: [Operator.Begin],
  [Operator.Note]: [],
  [Operator.Invoke]: [Operator.Begin],
  [Operator.Email]: [Operator.Begin],
  [Operator.Iteration]: [Operator.Begin],
  [Operator.IterationStart]: [Operator.Begin],
  [Operator.Code]: [Operator.Begin],
  [Operator.WaitingDialogue]: [Operator.Begin],
  [Operator.Agent]: [Operator.Begin],
  [Operator.TavilySearch]: [Operator.Begin],
  [Operator.QueritContents]: [Operator.Begin],
  [Operator.QueritSearch]: [Operator.Begin],
  [Operator.TavilyExtract]: [Operator.Begin],
  [Operator.StringTransform]: [Operator.Begin],
  [Operator.UserFillUp]: [Operator.Begin],
  [Operator.Tool]: [Operator.Begin],
  [Operator.Placeholder]: [Operator.Begin],
  [Operator.DataOperations]: [Operator.Begin],
  [Operator.ListOperations]: [Operator.Begin],
  [Operator.VariableAssigner]: [Operator.Begin],
  [Operator.VariableAggregator]: [Operator.Begin],
  [Operator.Parser]: [Operator.Begin], // pipeline
  [Operator.GeneralChunker]: [Operator.Begin],
  [Operator.TokenChunker]: [Operator.Begin],
  [Operator.TitleChunker]: [Operator.Begin],
  [Operator.Tokenizer]: [Operator.Begin],
  [Operator.Extractor]: [Operator.Begin],
  [Operator.Compiler]: [Operator.Begin],
  [Operator.File]: [Operator.Begin],
  [Operator.Loop]: [Operator.Begin],
  [Operator.LoopStart]: [Operator.Begin],
  [Operator.ExitLoop]: [Operator.Begin],
  [Operator.DocGenerator]: [Operator.Begin],
};

export const NodeMap = {
  [Operator.Begin]: 'beginNode',
  [Operator.Categorize]: 'categorizeNode',
  [Operator.ScoredSwitch]: 'scoredSwitchNode',
  [Operator.Retrieval]: 'retrievalNode',
  [Operator.Message]: 'messageNode',
  [Operator.DuckDuckGo]: 'ragNode',
  [Operator.Wikipedia]: 'ragNode',
  [Operator.PubMed]: 'ragNode',
  [Operator.BGPT]: 'ragNode',
  [Operator.ArXiv]: 'ragNode',
  [Operator.Google]: 'ragNode',
  [Operator.Bing]: 'ragNode',
  [Operator.GoogleScholar]: 'ragNode',
  [Operator.GitHub]: 'ragNode',
  [Operator.SearXNG]: 'ragNode',
  [Operator.KeenableSearch]: 'ragNode',
  [Operator.YouComSearch]: 'ragNode',
  [Operator.PerplexitySearch]: 'ragNode',
  [Operator.SofyaSearch]: 'ragNode',
  [Operator.Search1APISearch]: 'ragNode',
  [Operator.Search1APICrawl]: 'ragNode',
  [Operator.TinyFishSearch]: 'ragNode',
  [Operator.SearchApiSearch]: 'ragNode',
  [Operator.SerpWizSearch]: 'ragNode',
  [Operator.OctenSearch]: 'ragNode',
  [Operator.ExaSearch]: 'ragNode',
  [Operator.AutomatioSearch]: 'ragNode',
  [Operator.GainflowSearch]: 'ragNode',
  [Operator.BattleTraining]: 'ragNode',
  [Operator.Famulor]: 'ragNode',
  [Operator.SpecStreamSearch]: 'ragNode',
  [Operator.SpecStreamExtract]: 'ragNode',
  [Operator.ScrapeDoExtract]: 'ragNode',
  [Operator.AnySearchSearch]: 'ragNode',
  [Operator.AnySearchExtract]: 'ragNode',
  [Operator.Datacircle]: 'ragNode',
  [Operator.ExeSQL]: 'ragNode',
  [Operator.Switch]: 'switchNode',
  [Operator.WenCai]: 'ragNode',
  [Operator.YahooFinance]: 'ragNode',
  [Operator.Note]: 'noteNode',
  [Operator.Crawler]: 'ragNode',
  [Operator.Invoke]: 'ragNode',
  [Operator.Email]: 'ragNode',
  [Operator.Iteration]: 'iterationNode',
  [Operator.IterationStart]: 'iterationStartNode',
  [Operator.Code]: 'ragNode',
  [Operator.WaitingDialogue]: 'ragNode',
  [Operator.Agent]: 'agentNode',
  [Operator.Tool]: 'toolNode',
  [Operator.TavilySearch]: 'ragNode',
  [Operator.QueritContents]: 'ragNode',
  [Operator.QueritSearch]: 'ragNode',
  [Operator.UserFillUp]: 'ragNode',
  [Operator.StringTransform]: 'ragNode',
  [Operator.TavilyExtract]: 'ragNode',
  [Operator.Placeholder]: 'placeholderNode',
  [Operator.File]: 'fileNode',
  [Operator.Parser]: 'parserNode',
  [Operator.Tokenizer]: 'tokenizerNode',
  [Operator.GeneralChunker]: 'chunkerNode',
  [Operator.TokenChunker]: 'chunkerNode',
  [Operator.TitleChunker]: 'chunkerNode',
  [Operator.ManualChunker]: 'chunkerNode',
  [Operator.Extractor]: 'contextNode',
  [Operator.Compiler]: 'compilationNode',
  // The memory pipeline's message node: Begin feeds it the conversation of the
  // memory task, and it cuts that conversation into the windows the compiler
  // batches over. It is not a begin node — Begin is.
  [Operator.MemoryMessage]: 'memoryMessageNode',
  [Operator.DataOperations]: 'dataOperationsNode',
  [Operator.ListOperations]: 'listOperationsNode',
  [Operator.VariableAssigner]: 'variableAssignerNode',
  [Operator.VariableAggregator]: 'variableAggregatorNode',
  [Operator.Loop]: 'loopNode',
  [Operator.LoopStart]: 'loopStartNode',
  [Operator.ExitLoop]: 'exitLoopNode',
  [Operator.ExcelProcessor]: 'ragNode',
  [Operator.DocGenerator]: 'ragNode',
};

export enum BeginQueryType {
  Line = 'line',
  Paragraph = 'paragraph',
  Options = 'options',
  File = 'file',
  Integer = 'integer',
  Boolean = 'boolean',
  Object = 'object',
}

export const BeginQueryTypeIconMap = {
  [BeginQueryType.Line]: TextCursorInput,
  [BeginQueryType.Paragraph]: WrapText,
  [BeginQueryType.Options]: OptionIcon,
  [BeginQueryType.File]: CloudUpload,
  [BeginQueryType.Integer]: ListOrdered,
  [BeginQueryType.Boolean]: ToggleLeft,
  [BeginQueryType.Object]: Braces,
};

export const NoDebugOperatorsList = [
  Operator.Begin,
  Operator.Message,
  Operator.Switch,
  Operator.Iteration,
  Operator.UserFillUp,
  Operator.IterationStart,
  Operator.File,
  Operator.Parser,
  Operator.Tokenizer,
  Operator.GeneralChunker,
  Operator.TokenChunker,
  Operator.TitleChunker,
  Operator.Extractor,
  Operator.Compiler,
  Operator.Tool,
  Operator.Loop,
];

export const NoCopyOperatorsList = [
  Operator.File,
  Operator.Parser,
  Operator.Tokenizer,
  Operator.GeneralChunker,
  Operator.TokenChunker,
  Operator.TitleChunker,
  Operator.Extractor,
  Operator.Compiler,
];

export enum NodeHandleId {
  Start = 'start',
  End = 'end',
  Tool = 'tool',
  AgentTop = 'agentTop',
  AgentBottom = 'agentBottom',
  AgentException = 'agentException',
}

export enum VariableType {
  String = 'string',
  Array = 'array',
  File = 'file',
}

export enum AgentExceptionMethod {
  Comment = 'comment',
  Goto = 'goto',
}

export const PLACEHOLDER_NODE_WIDTH = 200;
export const PLACEHOLDER_NODE_HEIGHT = 60;
export const DROPDOWN_SPACING = 25;
export const DROPDOWN_ADDITIONAL_OFFSET = 50;
export const HALF_PLACEHOLDER_NODE_WIDTH = PLACEHOLDER_NODE_WIDTH / 2;
export const HALF_PLACEHOLDER_NODE_HEIGHT =
  PLACEHOLDER_NODE_HEIGHT + DROPDOWN_SPACING + DROPDOWN_ADDITIONAL_OFFSET;
export const DROPDOWN_HORIZONTAL_OFFSET = 28;
export const DROPDOWN_VERTICAL_OFFSET = 74;
export const PREVENT_CLOSE_DELAY = 300;

export enum VariableAssignerLogicalOperator {
  Overwrite = 'overwrite',
  Clear = 'clear',
  Set = 'set',
}

export enum VariableAssignerLogicalNumberOperator {
  Overwrite = VariableAssignerLogicalOperator.Overwrite,
  Clear = VariableAssignerLogicalOperator.Clear,
  Set = VariableAssignerLogicalOperator.Set,
  Add = '+=',
  Subtract = '-=',
  Multiply = '*=',
  Divide = '/=',
}

export const VariableAssignerLogicalNumberOperatorLabelMap = {
  [VariableAssignerLogicalNumberOperator.Add]: 'add',
  [VariableAssignerLogicalNumberOperator.Subtract]: 'subtract',
  [VariableAssignerLogicalNumberOperator.Multiply]: 'multiply',
  [VariableAssignerLogicalNumberOperator.Divide]: 'divide',
};

export enum VariableAssignerLogicalArrayOperator {
  Overwrite = VariableAssignerLogicalOperator.Overwrite,
  Clear = VariableAssignerLogicalOperator.Clear,
  Append = 'append',
  Extend = 'extend',
  RemoveFirst = 'remove_first',
  RemoveLast = 'remove_last',
}

export enum ExportFileType {
  // PDF = 'pdf',
  HTML = 'html',
  Markdown = 'md',
  DOCX = 'docx',
  Excel = 'xlsx',
}

export enum TypesWithArray {
  String = 'string',
  Number = 'number',
  Boolean = 'boolean',
  Object = 'object',
  ArrayString = 'array<string>',
  ArrayNumber = 'array<number>',
  ArrayBoolean = 'array<boolean>',
  ArrayObject = 'array<object>',
}

export const ArrayFields = [
  JsonSchemaDataType.Array,
  TypesWithArray.ArrayBoolean,
  TypesWithArray.ArrayNumber,
  TypesWithArray.ArrayString,
  TypesWithArray.ArrayObject,
];

export enum InputMode {
  Constant = 'constant',
  Variable = 'variable',
}

export enum LoopTerminationComparisonOperator {
  Contains = ComparisonOperator.Contains,
  NotContains = ComparisonOperator.NotContains,
  StartWith = ComparisonOperator.StartWith,
  EndWith = ComparisonOperator.EndWith,
  Is = 'is',
  IsNot = 'is not',
}

export const LoopTerminationStringComparisonOperator = [
  LoopTerminationComparisonOperator.Contains,
  LoopTerminationComparisonOperator.NotContains,
  LoopTerminationComparisonOperator.StartWith,
  LoopTerminationComparisonOperator.EndWith,
  LoopTerminationComparisonOperator.Is,
  LoopTerminationComparisonOperator.IsNot,
  ComparisonOperator.Empty,
  ComparisonOperator.NotEmpty,
];

export const LoopTerminationBooleanComparisonOperator = [
  LoopTerminationComparisonOperator.Is,
  LoopTerminationComparisonOperator.IsNot,
  ComparisonOperator.Empty,
  ComparisonOperator.NotEmpty,
];
// object or object array
export const LoopTerminationObjectComparisonOperator = [
  ComparisonOperator.Empty,
  ComparisonOperator.NotEmpty,
];

// string array or number array
export const LoopTerminationStringArrayComparisonOperator = [
  LoopTerminationComparisonOperator.Contains,
  LoopTerminationComparisonOperator.NotContains,
  ComparisonOperator.Empty,
  ComparisonOperator.NotEmpty,
];

export const LoopTerminationBooleanArrayComparisonOperator = [
  LoopTerminationComparisonOperator.Is,
  LoopTerminationComparisonOperator.IsNot,
  ComparisonOperator.Empty,
  ComparisonOperator.NotEmpty,
];

export const LoopTerminationNumberComparisonOperator = [
  ComparisonOperator.Equal,
  ComparisonOperator.NotEqual,
  ComparisonOperator.GreatThan,
  ComparisonOperator.LessThan,
  ComparisonOperator.GreatEqual,
  ComparisonOperator.LessEqual,
  ComparisonOperator.Empty,
  ComparisonOperator.NotEmpty,
];

export const LoopTerminationStringComparisonOperatorMap = {
  [TypesWithArray.String]: LoopTerminationStringComparisonOperator,
  [TypesWithArray.Number]: LoopTerminationNumberComparisonOperator,
  [TypesWithArray.Boolean]: LoopTerminationBooleanComparisonOperator,
  [TypesWithArray.Object]: LoopTerminationObjectComparisonOperator,
  [TypesWithArray.ArrayString]: LoopTerminationStringArrayComparisonOperator,
  [TypesWithArray.ArrayNumber]: LoopTerminationStringArrayComparisonOperator,
  [TypesWithArray.ArrayBoolean]: LoopTerminationBooleanArrayComparisonOperator,
  [TypesWithArray.ArrayObject]: LoopTerminationObjectComparisonOperator,
};

export enum AgentVariableType {
  Begin = 'begin',
  Conversation = 'conversation',
}

export const initialDocGeneratorValues = {
  output_format: DocGeneratorOutputFormat.Pdf,
  content: '',
  filename: '',
  header_text: '',
  footer_text: '',
  watermark_text: '',
  add_page_numbers: true,
  add_timestamp: true,
  font_size: 12,
  outputs: {
    doc_id: { type: 'string' },
    filename: { type: 'string' },
    mime_type: { type: 'string' },
    size: { type: 'number' },
    download: { type: 'string' },
  },
};

export enum WebhookMethod {
  Post = 'POST',
  Get = 'GET',
  Put = 'PUT',
  Patch = 'PATCH',
  Delete = 'DELETE',
  Head = 'HEAD',
}

export enum WebhookContentType {
  ApplicationJson = 'application/json',
  MultipartFormData = 'multipart/form-data',
  ApplicationXWwwFormUrlencoded = 'application/x-www-form-urlencoded',
  TextPlain = 'text/plain',
  ApplicationOctetStream = 'application/octet-stream',
}

export enum WebhookExecutionMode {
  Immediately = 'Immediately',
  Streaming = 'Streaming',
}

export enum WebhookSecurityAuthType {
  None = 'none',
  Token = 'token',
  Basic = 'basic',
  Jwt = 'jwt',
}

export enum WebhookRateLimitPer {
  Second = 'second',
  Minute = 'minute',
  Hour = 'hour',
  Day = 'day',
}

export const RateLimitPerList = Object.values(WebhookRateLimitPer);

export const WebhookMaxBodySize = ['1MB', '5MB', '10MB'];

export enum WebhookRequestParameters {
  File = VariableType.File,
  String = TypesWithArray.String,
  Number = TypesWithArray.Number,
  Boolean = TypesWithArray.Boolean,
  Object = TypesWithArray.Object,
}

export enum WebhookStatus {
  Testing = 'testing',
  Live = 'live',
  Stopped = 'stopped',
}

// Map BeginQueryType to TypesWithArray
export const BeginQueryTypeMap = {
  [BeginQueryType.Line]: TypesWithArray.String,
  [BeginQueryType.Paragraph]: TypesWithArray.String,
  [BeginQueryType.Options]: TypesWithArray.ArrayString,
  [BeginQueryType.File]: 'File',
  [BeginQueryType.Integer]: TypesWithArray.Number,
  [BeginQueryType.Boolean]: TypesWithArray.Boolean,
  [BeginQueryType.Object]: TypesWithArray.Object,
};

export const VariableRegex = /{([^{}]*)}/g;
