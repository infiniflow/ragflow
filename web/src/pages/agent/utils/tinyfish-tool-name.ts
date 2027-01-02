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

import { embeddedToolName } from './perplexity-tool-name';

// The backend registers the TinyFish tool as `tinyfish` with the canvas alias
// `tinyfishsearch`; the model-facing name is `tinyfish_search`.
export function isTinyFishOperator(value: unknown): boolean {
  return (
    typeof value === 'string' &&
    ['tinyfish', 'tinyfishsearch'].includes(
      value.trim().replace(/_/g, '').toLowerCase(),
    )
  );
}

// Tool names the Go Agent registry builds (`registry` keys and the Canvas
// aliases in `canvasToolNames`, internal/agent/tool/registry.go). Only these
// component names override a function name in `BuildByName`; other UI
// operators (Bing, for example) fall back to the function name.
// tinyfish-tool-name.test.ts keeps this list in step with the Go file.
export const goAgentToolNames: ReadonlySet<string> = new Set([
  'akshare',
  'anysearch_discover',
  'anysearch_extract',
  'anysearch_search',
  'anysearchdiscover',
  'anysearchextract',
  'anysearchsearch',
  'arxiv',
  'automatio',
  'automatio_search',
  'automatiosearch',
  'battle_training',
  'battletraining',
  'bgpt',
  'bm25_search',
  'code_exec',
  'codeexec',
  'contextdev_extract',
  'contextdevextract',
  'crawler',
  'datacircle',
  'dataset_navigation_by_tree',
  'deepl',
  'duckduckgo',
  'email',
  'exa',
  'exa_search',
  'exasearch',
  'execute_sql',
  'exesql',
  'gainflow',
  'gainflow_search',
  'gainflowsearch',
  'github',
  'google',
  'google_scholar',
  'google_scholar_search',
  'googlescholar',
  'hybrid_search',
  'jin10',
  'keenable',
  'keenablesearch',
  'octen',
  'octen_search',
  'octensearch',
  'onecli',
  'onecli_request',
  'oneclirequest',
  'perplexity',
  'perplexitysearch',
  'pubmed',
  'querit',
  'querit_contents',
  'querit_search',
  'queritcontents',
  'queritsearch',
  'qweather',
  'retrieval',
  'scrapedo_extract',
  'scrapedoextract',
  'search1api',
  'search1api_crawl',
  'search1apicrawl',
  'search1apisearch',
  'search_my_dataset',
  'search_my_dateset',
  'searchapi',
  'searchapisearch',
  'searxng',
  'serpwiz',
  'serpwiz_search',
  'serpwizsearch',
  'sofya',
  'sofyasearch',
  'specstream',
  'specstream_extract',
  'specstreamextract',
  'specstreamsearch',
  'tavily',
  'tavily_extract',
  'tavilyextract',
  'tavilysearch',
  'tinyfish',
  'tinyfish_search',
  'tinyfishsearch',
  'tushare',
  'vector_search',
  'web_crawler',
  'wencai',
  'wiki_query',
  'wikipedia',
  'wikipedia_search',
  'yahoo_finance',
  'yahoofinance',
  'youcom',
  'youcomsearch',
]);

function isGoAgentToolName(value: string) {
  return goAgentToolNames.has(value.trim().toLowerCase());
}

export function agentToolFunctionName(tool: unknown): string | undefined {
  if (!tool || typeof tool !== 'object') {
    return undefined;
  }
  const record = tool as Record<string, unknown>;
  const params = record.params as Record<string, unknown> | undefined;
  for (const candidate of [record.function_name, params?.function_name]) {
    if (typeof candidate === 'string' && candidate.trim()) {
      return candidate.trim();
    }
  }
  return undefined;
}

// Mirrors agentToolObject + BuildByName: the component name decides when it
// names TinyFish or another tool the Go registry builds; any other component
// name falls back to the function name, which may build the TinyFish tool.
export function isTinyFishToolRecord(tool: unknown): boolean {
  const componentName = embeddedToolName(tool);
  if (isTinyFishOperator(componentName)) {
    return true;
  }
  if (componentName && isGoAgentToolName(componentName)) {
    return false;
  }
  return isTinyFishOperator(agentToolFunctionName(tool));
}
