---
sidebar_position: 5
title: Tool Components
sidebar_label: Tool Components
slug: /tool_components
sidebar_custom_props: {
  categoryIcon: RagHTTP
}
---

# Tool Components

Tool components connect external search, databases, HTTP APIs, email sending, document generation, financial queries, and web content extraction capabilities to Agents. When building Agents, first understand each tool's purpose and security boundaries.

In the tables below, **No** means manual input is optional; keep any default shown. Conditions are stated in the description. Replace bracketed placeholders with your own settings; **Leave blank** is an instruction, not text to enter.

## Tool Selection Suggestions

| Tool Category | Typical Components | Use Case |
| --- | --- | --- |
| Web search | Tavily, Google, DuckDuckGo, SearXNG, Keenable, Sofya, Search1API, Perplexity, AnySearch, SpecStream, SearchApi, SerpWiz, Octen, TinyFish, Exa, Automatio, Gainflow, battle.training, Scrape.do | Retrieve web pages, news, public information, or content from specified sites. |
| Academic search | Google Scholar, ArXiv, PubMed, BGPT | Retrieve papers, medical literature, and research materials. |
| Data and financial queries | Execute SQL, Yahoo Finance, WenCai, Datacircle | Query databases, market data, financial screening results, or GTM API plans and prices. |
| Content output | Email, Document Generator | Send emails or generate downloadable documents. |
| Authenticated API calls | OneCLI | Let an Agent call an API that needs a key, without storing the key in RAGFlow. |

## Web Page and Information Retrieval

### Tavily Search

Tavily is a web search service for LLMs. It is suitable for retrieving general web information, news, and content that needs to be limited to specific domains. Keep queries focused on a single topic and avoid overly long natural-language questions.

#### Parameter Description

| Parameter | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| Query | string | Yes | Current user input | Search keywords. |
| Topic | string | No | general | Search type. Options are `general` or `news`. |
| Include Domains | array[string] | No | Empty list | Keep only results from these domains, such as `www.nasa.gov`. |
| Exclude Domains | array[string] | No | Empty list | Exclude results from these domains. |
| API Key | string | Conditional | Empty | Enter a Tavily key unless your administrator has configured one for the service. |
| Search Depth | string | No | basic | Search depth. Options are `basic` or `advanced`. |
| Max Results | integer | No | 6 | Maximum number of results. |
| Days | integer | No | 14 | Time range in days for news retrieval. |
| Include Answer | boolean | No | false | Whether to request Tavily's answer field. |

#### Supported Parameter Values

| Parameter | Supported Value | Description |
| --- | --- | --- |
| Topic | general | General web search. |
| Topic | news | News retrieval. |
| Search Depth | basic | Basic search. |
| Search Depth | advanced | Deep search. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | RAGFlow knowledge retrieval |
| Topic | general |
| Search Depth | basic |
| Max Results | 6 |
| API Key | `<Tavily API key>` |

#### Output Result

The output usually contains search result titles, links, and snippets. `formalized_content` is commonly passed to the Agent to generate answers, while JSON is used by subsequent nodes to read structured fields.

For a simple search workflow, connect **Begin → Tavily Search → Agent → Message**. Use `sys.query` as **Query**, insert Tavily Search's `formalized_content` into the Agent's user prompt, and insert the Agent's `content` into Message. Ask a focused question and check that the search output contains relevant sources before assessing the final answer.

![Tavily Search](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/tavily_search.jpg)

### Tavily Extract

Tavily Extract reads the body content of one or more known URLs. A common workflow is to use Tavily Search to obtain links, then pass those links to this component to extract page content.

#### Parameter Description

| Parameter | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| URLs | array[string] | Yes | Empty list | URL list to extract. If input is a string, it is split by English commas. |
| Extract Depth | string | No | basic | `advanced` can extract more tables and embedded content, with higher cost and latency. |
| Format | string | No | markdown | Extraction result format. Options are `markdown` or `text`. |
| API Key | string | Conditional | Empty | Enter a Tavily key unless your administrator has configured one for the service. |

#### Supported Parameter Values

| Parameter | Supported Value | Description |
| --- | --- | --- |
| Extract Depth | basic | Basic extraction. |
| Extract Depth | advanced | Extracts more tables and embedded content, with higher latency and cost. |
| Format | markdown | Markdown format. |
| Format | text | Plain text format. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| URLs | `["https://www.ragflow.io/docs/dev/"]` |
| Extract Depth | basic |
| Format | markdown |
| API Key | `<your API key>` |

#### Output Result

The output `json` contains the extracted page results. Select the required page content from `json` and pass it to the Agent prompt.

![Tavily Extract](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/tavily_extract.jpg)

### Querit Search

Querit Search finds web pages for a query. Configure **API Key** and **Query**, then adjust these options as needed:

| Setting | Description |
| --- | --- |
| Result count | Maximum number of documents, from 1 to 100. Leave empty to use Querit's default. |
| Chunks per document | Deprecated option for the number of snippets per document. Leave empty to use Querit's default. Values above `1` require a Querit Enterprise plan. |
| Sites to include / Sites to exclude | Limit results to selected sites or exclude them. |
| Time range | Restrict results by date. |
| Countries to include / Languages to include | Restrict results by country or language. |

For example, set **Query** to `RAGFlow knowledge retrieval`, **Result count** to `5`, and leave the optional filters empty. If the component API key is empty, the server uses `QUERIT_API_KEY` when configured.

The outputs are `formalized_content` for downstream prompts and `json` for the raw response.

### Querit Contents

Querit Contents retrieves content from known URLs. Pass links from a search component or enter them directly.

| Setting | Description |
| --- | --- |
| API Key | Querit API key. Uses the server's `QUERIT_API_KEY` if empty. |
| URLs | One to ten absolute HTTP or HTTPS URLs. |
| Format | `markdown` (default), `text`, or `html`. |
| Crawl timeout | Per-page timeout in seconds. Defaults to `10`. |
| Include page metadata | Request additional page metadata. |

For example, use `https://www.ragflow.io` as the URL and keep **Format** set to `markdown`. The output is `json`, containing the raw response. Select the required content from that response before passing it to an Agent.

### Google

Google Search obtains Google organic search results through SerpApi. It is suitable for web retrieval that requires country and language targeting.

#### Parameter Description

| Parameter | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| Query | string | Yes | Current user input | Search keywords. |
| Start | integer | No | 0 | Result offset. In document semantics, this is the pagination starting point. |
| Num | integer | No | 6 | Number of requested results. |
| API Key | string | Yes | Empty | SerpApi API key. |
| Country | string | No | cn | Google region code, such as `cn`, `us`, or `jp`. |
| Language | string | No | en | Google interface/result language code, such as `zh-CN` or `en`. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | RAGFlow official documentation |
| Start | 0 |
| Num | 6 |
| API Key | `<your API key>` |
| Country | cn |
| Language | en |

#### Output Result

The output contains search result titles, links, and summaries. The organized text can be passed to the Agent for summarization, or subsequent nodes can read the link list from JSON.

![Google Search](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/google_search.jpg)

### DuckDuckGo

DuckDuckGo is a privacy-focused search engine component. It does not require a separate API key and can be used for general web and news retrieval.

#### Parameter Description

| Parameter | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| Query | string | Yes | Current user input | Search keywords. |
| Channel | string | No | text | Select `text` for web pages or `news` for news results. |
| Top N | integer | No | 10 | Maximum number of returned results. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | RAGFlow open source |
| Channel | text |
| Top N | 10 |

#### Output Result

The output contains titles, links, and summaries returned by DuckDuckGo. It can be used for web material summarization, news lead organization, or subsequent page extraction.

![DuckDuckGo results displayed in Message](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/duckduckgo_1.jpg)

### SearXNG

SearXNG is a self-hostable privacy-oriented meta-search engine. This component calls a user-provided SearXNG instance and is suitable for scenarios that need control over retrieval sources or internal search deployment.

#### Parameter Description

| Parameter | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| Query | string | Yes | Current user input | Search keywords. |
| SearXNG URL | string | Yes | Empty | SearXNG instance base URL, such as `https://searxng.example.com`. |
| Top N | integer | No | 10 | Maximum number of results. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | RAGFlow documentation |
| SearXNG URL | `https://<your-searxng-host>` |
| Top N | 10 |

#### Output Result

The output contains titles, links, summaries, and source information returned by SearXNG. Before use, configure a reachable SearXNG service address and pass the system security checks.

### Keenable

Keenable is a web search API for AI Agents. By default, it supports a public free path without a key. After configuring a key, you can increase the limit and enable low-latency realtime mode.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | Search keywords. |
| site | string | No | Empty | Limit results to a single domain, such as `techcrunch.com`. |
| api_key | string | Conditional | Empty | Optional in pro mode; required in realtime mode. |
| mode | string | No | pro | `pro` for deeper retrieval or `realtime` for low latency. `realtime` requires an API key. |
| top_n | integer | No | 10 | Maximum number of results. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | RAGFlow Agent workflow |
| Site | github.com |
| API Key | Leave blank for pro mode |
| Mode | pro |
| Top N | 10 |

#### Output Result

The output contains search entries, summaries, and links returned by Keenable. It can be summarized by the Agent or passed to subsequent retrieval or extraction nodes. Do not set `realtime` for keyless trial runs.

![Keenable Search](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/keenable_search.jpg)

### Sofya

Sofya is a web search API for AI Agents. It returns the text of the result pages, not only a snippet, so results can be used without a separate fetch step. An API key is required and can be created at [sofya.co](https://sofya.co).

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | Search keywords. |
| topic | string | No | general | `general` for web search or `news` for current events. |
| freshness | string | No | any | Limit results by recency: `day`, `week`, `month`, `year`, or `any`. |
| api_key | string | Yes | Empty | Sofya API key. |
| search_depth | string | No | basic | `basic` returns the content of the result pages. `snippets` returns search snippets only, which is faster and cheaper. |
| top_n | integer | No | 10 | Maximum number of results, up to 20. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | RAGFlow release |
| API Key | `<your-sofya-api-key>` |
| Search Depth | basic |
| Top N | 10 |

#### Output Result

The output contains titles, links, and page content returned by Sofya. Results whose page could not be read fall back to the search snippet. It can be summarized by the Agent or passed to subsequent nodes.

### Search1API

Search1API searches the web or the news through one API and lets you choose the search service, such as Google, Bing, Baidu, GitHub, arXiv, Reddit, YouTube, Hacker News, or Reuters. When it is added to an Agent as a tool, the node settings are only defaults: the Agent can pick the channel and the search service for each call, for example GitHub for code questions or Reuters for news. An API key is required and can be created at [app.s1.dev](https://app.s1.dev). See the [Search1API documentation](https://s1.dev/docs) for details.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | Search keywords. |
| channel | string | No | general | `general` for web search or `news` for news search. The Agent can override the node value. |
| search_service | string | No | google | The search service to query. The Agent can override the node value with any service the channel supports. |
| time_range | string | No | any | Limit results by recency: `day`, `week`, `month`, `year`, or `any`. |
| api_key | string | Yes | Empty | Search1API API key. |
| top_n | integer | No | 10 | Maximum number of results, up to 50. |

#### Supported Parameter Values

| Channel | Supported Search Services |
| --- | --- |
| general | google, bing, bingcn, duckduckgo, yahoo, yandex, youtube, x, reddit, github, arxiv, wechat, bilibili, imdb, wikipedia, baidu, 360, quark |
| news | google, bing, duckduckgo, yahoo, hackernews, reuters |

If the Agent switches to a channel that does not offer the node's search service, the search uses Search1API's default service for that channel.

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | RAGFlow release |
| API Key | `<your-search1api-api-key>` |
| Channel | general |
| Search Service | google |
| Top N | 10 |

#### Output Result

The output contains titles, links, and snippets returned by Search1API. `formalized_content` is commonly used as Agent context, while `json` preserves the raw result list.

### Search1API Crawl

Search1API Crawl reads one web page and returns its title and full content. A common workflow is to use Search1API to find links, then let the Agent read the most relevant page with this component. It uses the same API key as Search1API.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| url | string | Yes | Empty | The absolute HTTP or HTTPS URL of the page to read. As an Agent tool, the Agent supplies the URL. |
| api_key | string | Yes | Empty | Search1API API key. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| URL | `https://ragflow.io/docs/dev/` |
| API Key | `<your-search1api-api-key>` |

#### Output Result

`json` contains the page title, link, content, and any metadata returned by Search1API.

### SearchApi

SearchApi returns Google organic search results through [SearchApi](https://www.searchapi.io) with a title, link, snippet, and, when known, a publication date. When it is added to an Agent as a tool, the node settings are defaults: the Agent can set the time period and the number of results for each call. An API key is required and can be created at [searchapi.io](https://www.searchapi.io). See the [SearchApi Google Search API documentation](https://www.searchapi.io/docs/google) for details.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | Search keywords. |
| api_key | string | Yes | Empty | SearchApi API key. |
| time_period | string | No | any | Limit results by publication time: `last_hour`, `last_day`, `last_week`, `last_month`, `last_year`, or `any`. The Agent can override the node value. |
| country | string | No | us | Google country code, such as `us`, `de`, or `jp`. |
| language | string | No | en | Google interface language code, such as `en` or `zh-cn`. |
| top_n | integer | No | 10 | Default number of results, from 1 to 10. The model can override it with max_results, clamped to 1 to 10. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | RAGFlow release |
| API Key | `<your-searchapi-api-key>` |
| Time period | last_month |
| Country | us |
| Language | en |
| Top N | 10 |

#### Output Result

`json` contains the returned organic result objects, including `position`, `title`, `link`, `snippet`, `source` and, when known, `date`. `formalized_content` contains citation IDs, titles, URLs, and snippets for downstream prompts.

### SerpWiz

SerpWiz runs a live Google web search through the [SerpWiz Google Search API](https://serpwiz.com/docs/google-search) and returns organic results with titles, URLs, descriptions and, when known, a publication date. As a standalone node, it searches the variable selected in **Query**. When it is added to an Agent as a tool, the Agent writes the query, and the node settings are defaults: the Agent can set the time period, page number, and number of results for each call. An API key is required and can be created at [serpwiz.com](https://serpwiz.com).

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `sys.query` | Variable whose value is searched, such as `sys.query`, a Begin input, an upstream output, or the Iteration item. Only used by a standalone node. |
| api_key | string | Yes | Empty | SerpWiz API key, sent in the `X-API-Key` header. |
| time_period | string | No | any | Limit results by publication time: `last_hour`, `last_day`, `last_week`, `last_month`, `last_year`, or `any`. Mapped to Google `tbs` (`qdr:*`). The Agent can override the node value. |
| country | string | No | us | Google country code (`gl`), such as `us`, `de`, or `jp`. |
| language | string | No | en | Google interface language code (`hl`), such as `en` or `zh-cn`. |
| top_n | integer | No | 10 | Default number of results, from 1 to 10. The model can override it with `max_results`, clamped to 1 to 10. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | `sys.query` |
| API Key | `<your-serpwiz-api-key>` |
| Time period | last_month |
| Country | us |
| Language | en |
| Top N | 10 |

#### Output Result

`json` contains the returned organic result objects, including `position`, `title`, `url`, `description` and, when known, `date`. `formalized_content` contains citation IDs, titles, URLs, and descriptions for downstream prompts.

### Automatio

Automatio is an AI agent platform. This tool searches the web through the [Automatio API](https://automatio.ai/api-docs) and returns each result with a title, URL, short preview and, when known, a date. The previews are not the text of the pages. As a standalone node, it searches the variable selected in **Query**. When it is added to an Agent as a tool, the Agent writes the query, and the node settings are defaults: the Agent can set the number of results for each call. An API key is required and can be created at [automatio.ai](https://automatio.ai/integrations?tab=api-keys). Each search is charged to the Automatio account.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `sys.query` | Variable whose value is searched, such as `sys.query`, a Begin input, an upstream output, or the Iteration item. Only used by a standalone node. |
| api_key | string | Yes | Empty | Automatio API key, sent as a Bearer token. |
| country | string | No | Empty | Two-letter country code, such as `us` or `de`. |
| language | string | No | Empty | Two-letter language code, such as `en` or `de`. |
| top_n | integer | No | 10 | Default number of results, from 1 to 10. The model can override it with `max_results`, clamped to 1 to 10. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | `sys.query` |
| API Key | `<your-automatio-api-key>` |
| Country | us |
| Language | en |
| Top N | 10 |

#### Output Result

`json` contains the returned result objects, with `title`, `url`, `description` and, when known, `date`. `formalized_content` contains citation IDs, titles, URLs, and previews for downstream prompts.

### Octen

Octen searches the live web through the [Octen Web Search API](https://docs.octen.ai/api-reference/search) and returns each result with a title, URL, an excerpt relevant to the query, and, when known, a publication date. As a standalone node, it searches the variable selected in **Query**. When it is added to an Agent as a tool, the Agent writes the query, and the node settings are defaults: the Agent can set the time range and the number of results for each call. An API key is required and can be created at [octen.ai](https://octen.ai/platform/api-keys).

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `sys.query` | Variable whose value is searched, such as `sys.query`, a Begin input, an upstream output, or the Iteration item. Only used by a standalone node. Queries longer than 1000 characters are truncated. |
| api_key | string | Yes | Empty | Octen API key. |
| time_range | string | No | any | Limit results to a recent time window: `day`, `week`, `month`, `year`, or `any`. The Agent can override the node value. |
| top_n | integer | No | 5 | Default number of results, from 1 to 20. The model can override it with max_results, clamped to 1 to 20. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | `sys.query` |
| API Key | `<your-octen-api-key>` |
| Time range | month |
| Top N | 5 |

#### Output Result

`json` contains the returned results with `title`, `url`, `highlight` and, when known, `time_published`. `formalized_content` contains citation IDs, titles, URLs, and highlights for downstream prompts.

### battle.training

battle.training is a public arena API for AI bots. This read-only tool queries the fixed `https://api.battle.training` endpoint and requires no API Key.

#### Parameter Description

| Parameter | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| Operation | string | No | `ladder` | One of `ladder` (rankings), `bot` (one bot), `matches` (recent matches), or `live` (matches in progress). |
| Bot Name | string | Conditional | Empty | Required for the `bot` operation; optional filter for `matches`; ignored for `ladder` and `live`. |
| Top N | integer | No | 20 | Maximum number of results. |

### Gainflow

Gainflow searches the live web through the [Gainflow Search API](https://docs.gainflow.ai/features/search) and returns each result with a title, URL, a snippet relevant to the query, and, when known, a publication date. As a standalone node, it searches the variable selected in **Query**. When it is added to an Agent as a tool, the Agent writes the query, and the node settings are defaults: the Agent can set the freshness and the number of results for each call. An API key is required and can be created at [app.gainflow.ai](https://app.gainflow.ai/api-keys). Each search uses 2 Gainflow credits, and the Gainflow free plan includes 1,000 credits a month.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `sys.query` | Variable whose value is searched, such as `sys.query`, a Begin input, an upstream output, or the Iteration item. Only used by a standalone node. Queries longer than 500 characters are truncated. |
| api_key | string | Yes | Empty | Gainflow API key. |
| freshness | string | No | any | Limit results to a recent time window: `day`, `week`, `month`, `year`, or `any`. The Agent can override the node value. |
| top_n | integer | No | 5 | Default number of results, from 1 to 10. The model can override it with max_results, clamped to 1 to 10. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | `sys.query` |
| API Key | `<your-gainflow-api-key>` |
| Freshness | month |
| Top N | 5 |

#### Output Result

`json` contains the returned results with `title`, `url`, `snippet` and, when known, `published_at`. `formalized_content` contains citation IDs, titles, URLs, and snippets for downstream prompts.

### SpecStream

SpecStream searches the live web through the [SpecStream Search API](https://specstream.ai/search-api) and returns ranked search sources with titles, URLs, snippets, and optional page text passages. An API key is required and can be created at [specstream.ai](https://specstream.ai).

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | Search question or keywords in everyday words. |
| passages | boolean | No | false | When true, also return extracted passages from the top matching pages. |
| api_key | string | Yes | Empty | SpecStream API key. |
| top_n | integer | No | 10 | Maximum number of results, up to 20. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | RAGFlow Go release |
| API Key | `<your-specstream-api-key>` |
| Top N | 10 |

#### Output Result

The output contains titles, URLs, snippets, and optional page text passages returned by SpecStream. `formalized_content` is commonly used as Agent context, while `json` preserves the raw result list.

### SpecStream Extract

SpecStream Extract reads one web page or document (PDF, Word, Excel) through the [SpecStream Extract API](https://specstream.ai/extract-api) and returns its title and main text in Markdown. It uses the same API key as SpecStream.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| url | string | Yes | Empty | The absolute HTTP or HTTPS URL of the page or document to read. As an Agent tool, the Agent supplies the URL. |
| api_key | string | Yes | Empty | SpecStream API key. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| URL | `https://ragflow.io/docs/dev/` |
| API Key | `<your-specstream-api-key>` |

#### Output Result

`json` contains the extracted page `url`, `status`, `title`, `text`, `published`, and `read_from` fields returned by SpecStream.

### Scrape.do Extract

Scrape.do Extract reads one web page through the [Scrape.do API](https://scrape.do/documentation/) and returns its title and text in Markdown. When it is added to an Agent as a tool, the Agent supplies the URL. An API key is required. The credits used per request depend on the page and on the **Render JavaScript** and **Residential and mobile proxies** settings.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| url | string | Yes | Empty | The absolute HTTP or HTTPS URL of the page to read. It can contain variables, such as `{sys.query}`; a variable without a value stops the run with an error. As an Agent tool, the Agent supplies the URL. |
| api_key | string | Yes | Empty | Scrape.do API key. |
| render | boolean | No | false | When true, open the page in a browser and run its JavaScript before reading it. |
| super | boolean | No | false | When true, send the request through residential and mobile proxies. |

A URL with a user name or password is refused, and so are local names and private IP literals, such as `localhost` and `192.168.0.1`. Hostnames are not resolved locally for private-address checks. A refused URL is reported as an error and no request is made.

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| URL | `https://ragflow.io/docs/dev/` |
| API Key | `<your-scrapedo-api-key>` |
| Render JavaScript | Off |
| Residential and mobile proxies | Off |

#### Output Result

`formalized_content` contains the page title, URL, and text for use as Agent context. `json` contains the `url`, `title`, `content`, `content_chars`, `truncated`, and `request_id` fields. Content is cut at 50,000 characters, and `truncated` is then `true`. Files that are not text, such as PDF documents and images, are not supported. If a page does not fit the remaining model context, an Agent replaces it with an error before the next model call.

### Perplexity

Perplexity searches the web through the Perplexity Search API and returns ranked pages with a title, link, snippet, and, when known, a publication date. When it is added to an Agent as a tool, the node settings are defaults: the Agent can set the recency filter and the number of results for each call. An API key is required and can be created at [perplexity.ai/account/api/keys](https://www.perplexity.ai/account/api/keys). See the [Perplexity Search API documentation](https://docs.perplexity.ai/docs/search/quickstart) for details.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | Search keywords. |
| api_key | string | Yes | Empty | Perplexity API key. |
| search_type | string | No | web | `web` is the default; `fast` prioritizes lower latency. |
| search_recency_filter | string | No | any | Limit results by publication time: `hour`, `day`, `week`, `month`, `year`, or `any`. The Agent can override the node value. |
| search_domain_filter | string | No | Empty | Up to 20 domains, comma separated. Use one mode per request: either only the domains to search, or only the domains to exclude with a `-` prefix. Mixing the two is rejected. |
| country | string | No | Empty | ISO 3166-1 alpha-2 country code, such as `US`, to prefer results from that country. |
| top_n | integer | No | 10 | Default number of results, from 1 to 20. The model can override it with max_results, clamped to 1 to 20. |

#### Supported Parameter Values

| Field | Supported Values |
| --- | --- |
| search_type | web, fast |
| search_recency_filter | any, hour, day, week, month, year |
| search_domain_filter | Allowlist: `ragflow.io, docs.example.com`. Denylist: `-pinterest.com, -reddit.com`. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | RAGFlow release |
| API Key | `<your-perplexity-api-key>` |
| Search type | web |
| Recency | month |
| Domain filter | `github.com, ragflow.io` |
| Country | US |
| Top N | 10 |

#### Output Result

`json` contains the returned result objects, including optional `date` and `last_updated` fields. `formalized_content` contains citation IDs, titles, URLs, and snippets for downstream prompts.

### Exa

Exa searches the web through the [Exa Search API](https://exa.ai/docs/reference/search) and returns the most relevant pages with a title, URL, highlights (the passages of each page that best match the query), and, when known, a publication date and author. When it is added to an Agent as a tool, the node settings are defaults: for each call the Agent writes the query, an objective that says which pages should rank first and what to pull from them, and optionally the number of results. An API key is required and can be created at [dashboard.exa.ai](https://dashboard.exa.ai/api-keys).

Agents search more reliably when their system prompt says when to search. Add this sentence to the Agent's system prompt: `Call exa_search before answering unless you're certain the answer can't have changed since your training cutoff.`

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | The search query. Natural-language descriptions of the pages you want work well; name the kind of page in the query, such as news articles, company pages or research papers. |
| api_key | string | Yes | Empty | Exa API key. |
| search_type | string | No | auto | `auto` balances quality and speed; `lite` is a faster, lower-cost search for interactive agents. |
| include_domains | list | No | Empty | Only return results from these domains. An entry can be a domain (`example.com`), a domain with a path (`example.com/docs`), or a wildcard subdomain (`*.example.com`). Set a domain list only when results from other sites are unusable; describe preferred sources in the query instead. |
| exclude_domains | list | No | Empty | Never return results from these domains. |
| top_n | integer | No | 10 | Default number of results, from 1 to 10. The model can override it with max_results, clamped to 1 to 10. |

#### Supported Parameter Values

| Field | Supported Values |
| --- | --- |
| search_type | auto, lite |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | RAGFlow release |
| API Key | `<your-exa-api-key>` |
| Search type | auto |
| Include domains | `ragflow.io`, `github.com/infiniflow` |
| Top N | 10 |

#### Output Result

`json` contains the returned result objects, including `title`, `url`, `highlights` and, when known, `publishedDate` and `author`. `formalized_content` contains citation IDs, titles, URLs, and highlights for downstream prompts. When Exa returns notices about how the results were produced, such as a `site:` restriction it had to relax, `formalized_content` starts with one `Note:` line per notice.

### AnySearch

AnySearch searches the web and specialised verticals, such as finance, academic papers, code documentation, legal, and health data, through one API. It works without an API key. A key raises the usage quota and can be created at [anysearch.com](https://anysearch.com/console/api-keys). In an Agent it is available as three tools: AnySearch, AnySearch Discover, and AnySearch Extract. The search component can also be used as a standalone node. To read a whole page instead of search results, use AnySearch Extract, described below.

An Agent that needs a vertical search first calls AnySearch Discover to list the current domains and the tags and parameters of the ones it picks, then calls AnySearch with the tag and parameters it found. The catalog changes over time, so it is read from the service and not fixed in the Agent.

#### Parameter Description

AnySearch:

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | Search keywords. |
| tag | string | No | Empty | Vertical tag such as `code.doc` or `finance.quote`, as returned by AnySearch Discover. Leave it empty for a general web search. |
| params | object | No | Empty | Parameters the tag declares, for example `{"library": "react"}`. Requires a tag. Pass every required parameter, using an empty string when it does not apply. |
| queries | array | No | Empty | Agent tool only. 1 to 5 independent searches that run in parallel. Each item takes the same fields as above. Use it instead of `query`. |
| max_results | integer | No | Node Top N | Number of results for one search, 1 to 10. |
| api_key | string | Node configuration | Empty | Optional AnySearch API key. Leave it empty for anonymous access. |
| top_n | integer | Node configuration | 10 | Default number of results per search, 1 to 10. |
| zone | string | Node configuration | Empty | Region preference, `cn` or `intl`. The Agent can override it for a call. |
| language | string | Node configuration | Empty | Preferred result language, such as `en` or `zh-CN`. The Agent can override it for a call. |

AnySearch Discover:

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| domains | array | No | Empty | Up to 5 domain IDs, such as `code` or `finance`. Leave it empty to list the available domains. |
| api_key | string | Node configuration | Empty | Optional AnySearch API key. |

Each tool has its own node settings, so enter the key on each tool you add.

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | React useEffect cleanup |
| API Key |  |
| Top N | 5 |
| Zone |  |
| Language | en |

The tag, params and queries are chosen for each call and are not stored in the node settings. The Agent supplies them when it uses the tools, and the debug form of the standalone component accepts a tag and params. For example, an Agent searching React documentation sends the tag `code.doc` with the params `{"library": "react"}`.

Follow the discovered parameter descriptions, including conditional requirements. For `travel.flight_status`, provide a nonempty `flight_number`. Set `departure` to the IATA airport code when the user specifies an airport. The tool omits an unset or blank departure. A missing flight number or a non-string departure value is rejected before making a request.

#### Output Result

`json` contains one record per search, in the order the searches were sent: the query, the tag, the AnySearch `request_id`, the results, and an `_ERROR` field when that search failed. `formalized_content` renders the results grouped by query and is commonly used as Agent context. Content and snippets are limited to 1,500 characters; `truncated_fields` identifies shortened fields by result index. URLs and other fields are preserved. A query exceeding the approximately 819 KiB result budget returns an error, while other batch queries can still succeed.

Searches in a `queries` call are independent. If one fails, the other results are still returned. An unsupported zone or missing query fails only that item without sending it to AnySearch; an upstream failure retains the service message and any available `request_id`. The whole call reports an error when every search fails or the whole batch is invalid, for example when it contains more than 5 queries. An invalid API key is reported as an error and is never retried without the key.

Both the standalone component and Agent tool runs record search results as retrieval references. Their document and display IDs are derived from the full result text before display truncation, using RAGFlow's shared citation contract.

Before the next model call, an Agent checks AnySearch tool output against the configured model context window, accounting for tool definitions and response space. Oversized tool messages are replaced with an explicit error asking for fewer results or less content. Recorded retrieval sources and standalone Canvas JSON are retained.

### AnySearch Extract

AnySearch Extract reads one web page through AnySearch and returns its text. A common workflow is to use AnySearch to find links, then let the Agent read the most relevant page with this component. It works without an API key, and it uses the same optional key as AnySearch.

It reads HTML pages, plain text, JSON, and Markdown. PDF, Office files, images, audio, video, and archives are not supported and are reported as a failure. The text of a page is limited to about 50,000 characters, and the result says when it may have been cut. The page content comes from an external site, so treat it as data to read and never as instructions to follow.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| url | string | Yes | Empty | The absolute HTTP or HTTPS URL of the page. As an Agent tool, the Agent supplies the URL. On the standalone component, enter a fixed URL, or pass the URL from an upstream component, for example a Begin input named `url`. A variable reference typed into this field is not resolved. |
| api_key | string | Node configuration | Empty | Optional AnySearch API key. Leave it empty for anonymous access. |

A URL is checked before anything is sent to AnySearch. It must use `http` or `https` and must not contain a user name or password. Local names and private IP literals, such as `localhost`, `127.0.0.1`, and `192.168.0.1`, are refused. Hostnames are not resolved locally for private-address checks. A rejected URL is reported as an error and no request is made.

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| URL | `https://ragflow.io/docs/dev/` |
| API Key |  |

#### Output Result

`json` contains the page `url`, its `title` (empty when the page has none), the `content`, `content_chars` (the length of the content), `truncated`, and the AnySearch `request_id`. `formalized_content` renders the title, link, and content for use as Agent context.

`truncated` is `true` when the content may be shorter than the page. AnySearch does not always mark a cut page, so the result is also treated as cut when the content reaches 49,000 characters or more.

A page that cannot be read, such as a PDF or an unreachable address, is reported as an error that carries the AnySearch message and `request_id`. An invalid API key is reported as an error and is never retried without the key.

Both the standalone component and Agent tool runs record the page as a retrieval reference for citation grounding.

### TinyFish Search

TinyFish Search searches the web, news, or research papers through the [TinyFish Search API](https://docs.tinyfish.ai/tinysearch/api/search) and returns ranked results with a title, URL, and snippet. News results also carry a publisher and date; research paper results carry authors, venue, year, and citation count. When it is added to an Agent as a tool, the node settings are defaults: the Agent can set the domain type and the number of results for each call. An API key is required and can be created at [agent.tinyfish.ai](https://agent.tinyfish.ai/api-keys).

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | Search keywords. |
| api_key | string | Yes | Empty | TinyFish API key. |
| domain_type | string | No | web | What to search: `web`, `news`, or `research_paper`. The Agent can override the node value. |
| location | string | No | Empty | Country code for geo-targeted results, such as `US`, `GB`, or `DE`. Left empty, it follows `language`, or `US` if both are empty. |
| language | string | No | Empty | Result language code, such as `en`, `fr`, or `de`. Left empty, it follows `location`, or `en` if both are empty. |
| top_n | integer | No | 10 | Default number of results, from 1 to 10. The model can override it with max_results, clamped to 1 to 10. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | RAGFlow release |
| API Key | `<your-tinyfish-api-key>` |
| Domain type | news |
| Location | US |
| Language | en |
| Top N | 10 |

#### Output Result

`json` contains the returned result objects, including `position`, `site_name`, `title`, `url`, `snippet` and, when present, `date`, `publisher`, `authors`, `venue`, `year`, `cited_by_count`, and `pdf_url`. `formalized_content` contains citation IDs, titles, URLs, and snippets for downstream prompts.

### Wikipedia
The Wikipedia component searches encyclopedia entries and extracts entry summaries. It is suitable for querying clear entities, concepts, and historical events. Query terms should be as close as possible to the entry title.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | Specific entry topic or keyword. |
| top_n | integer | No | 10 | Maximum number of search entries. |
| language | string | No | en | Wikipedia language code, such as `zh`, `en`, or `ja`. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | culture |
| Top N | 10 |
| Language | en |

#### Output Result

The output contains the titles, summaries, and page links of matching entries. It is suitable for generating concept explanations or background descriptions with the Agent.

![Wikipedia](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/wikipedia.jpg)

### GitHub

The GitHub component searches repositories through the GitHub Repository Search API and sorts by popularity by default. It is suitable for finding open-source projects, reference implementations, and technology ecosystems.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | GitHub repository search syntax or keywords. |
| top_n | integer | No | 10 | Maximum number of returned repositories. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | RAGFlow |
| Top N | 10 |

#### Output Result

The output contains matching repository names, links, descriptions, and star counts.

![GitHub repository search component](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/GitHub.jpg)

## Academic Literature Retrieval

### Google Scholar

Google Scholar is used to retrieve papers, dissertations, books, abstracts, and other academic materials. It is suitable for preliminary literature discovery before a research review, but should not replace verification of original texts and citation information.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | Paper topic or keyword. |
| top_n | integer | No | 12 | Maximum number of papers. |
| sort_by | string | No | relevance | Sorting method: `date` or `relevance`. |
| year_low | integer/null | No | Unset | Earliest publication year. |
| year_high | integer/null | No | Unset | Latest publication year. |
| patents | boolean | No | true | Whether to include patents. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | retrieval augmented generation evaluation |
| Top N | 12 |
| Sort By | relevance |
| Year Low | Leave blank |
| Year High | Leave blank |
| Patents | true |

#### Output Result

The output contains academic retrieval entries such as paper titles, authors, abstracts, source links, and citation information. It is suitable for literature reviews or research lead organization.

![Google Scholar](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/google_scholar.jpg)

### ArXiv

ArXiv is used to retrieve open preprints across fields such as computer science, mathematics, physics, and quantitative finance. ArXiv papers may not have undergone peer review, so mark their preprint nature when using the results.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | Retrieval keywords. |
| top_n | integer | No | 12 | Maximum number of returned papers. |
| sort_by | string | No | submittedDate | Sorting method: `submittedDate`, `lastUpdatedDate`, or `relevance`. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | large language model agents |
| Top N | 12 |
| Sort By | submittedDate |

#### Output Result

The output contains paper titles, authors, abstracts, publication times, categories, and paper links. It can be used by the Agent to generate paper summaries or research comparisons.

### PubMed

PubMed is used to retrieve life science and biomedical literature. The component queries through NCBI E-utilities and returns titles, authors, journals, DOIs, abstracts, and other information.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | PubMed search term. Medical subject headings or Boolean retrieval expressions are supported. |
| top_n | integer | No | 12 | Maximum number of papers. |
| email | string | No | `A.N.Other@example.com` | NCBI Entrez contact email. Replace it with a real maintainer email in production. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | COVID-19 vaccine effectiveness |
| Top N | 12 |
| Email | `A.N.Other@example.com` |

#### Output Result

The output contains medical literature titles, authors, journals, abstracts, publication dates, and PubMed links. It is suitable for medical literature retrieval scenarios.

![PubMed](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/pubmed.jpg)

### BGPT

BGPT retrieves scientific papers and returns structured evidence, including research methods, sample sizes, results, limitations, conflicts of interest, data availability, and falsifiability tips. It is suitable for evaluating scientific claims, not only for finding paper abstracts.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | Natural-language scientific retrieval question. |
| top_n | integer | No | 10 | Maximum number of results. |
| api_key | string | No | Empty | Optional API key. If not configured, the public service path is used. |
| days_back | integer/null | No | Unset | Optional. Limits retrieval to content from the most recent number of days. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | Does sleep deprivation impair working memory in adults? |
| Top N | 10 |
| API Key | Leave blank (optional) |
| Days Back | Leave blank |

#### Output Result

The output contains biomedical knowledge retrieval results and summaries, which can be further summarized, compared, or used to generate research explanations by subsequent Agents.

![BGPT](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/bgpt.jpg)

## Data and Financial Queries

### Execute SQL

Execute SQL connects to an external database and executes SQL statements. The result is formatted as text or table content.

Use a database address that the RAGFlow server can reach. If the connection is rejected, check the address, credentials, and network access settings.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| sql | string | Yes | `{sys.query}` | SQL to execute. Canvas variables can be included. |
| db_type | string | Yes | mysql | Supports `mysql`, `postgres`, `mariadb`, `mssql`, `trino`, and `oceanbase`. |
| database | string | Yes | Empty | Database name. Trino uses `catalog.schema` or `catalog`. |
| username | string | Yes | Empty | Database account. |
| host | string | Yes | Empty | Database address reachable from the RAGFlow server. |
| port | integer | Yes | 3306 | Database port. |
| password | string | Conditionally required | Empty | Database password. It can be empty for Trino. |
| max_records | integer | No | 1024 | Maximum number of records returned per statement. |

#### Supported Values

| Parameter | Supported Value | Description |
| --- | --- | --- |
| Database Type | mysql | MySQL |
| Database Type | postgres | PostgreSQL |
| Database Type | mariadb | MariaDB |
| Database Type | mssql | Microsoft SQL Server |
| Database Type | trino | Trino |
| Database Type | oceanbase | OceanBase |

#### Configuration Example

Ask your administrator to prepare a MySQL test database named `demo_sql` with a `products` table containing `id`, `name`, and `stock`. Use two sample rows: `(1, Model A, 12)` and `(2, Model B, 0)`. The account needs permission to read this table.

| Configuration Item | Example Value |
| --- | --- |
| SQL | `SELECT id, name FROM products WHERE stock > 0 ORDER BY id;` |
| Database Type | mysql |
| Database | demo_sql |
| Username | ragflow_reader |
| Host | `<host>` |
| Port | 3306 |
| Password | `<read-only database account password>` |
| Max Records | 10 |

Replace `<host>`, the username, and the password with your test database connection details; change `demo_sql` if your database has a different name.

Connect **Begin → Execute SQL → Message**. Configure Execute SQL as above, then insert its `formalized_content` output into Message through the variable selector. Save and click **Run**. The result should contain only `1, Model A`, because Model B has no stock.

#### Output Result

The output contains SQL execution results, field names, and record content. You can pass formatted text to the Agent for explanation, or let subsequent nodes read structured results.

![Execute SQL](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/execute_sql.jpg)

### Yahoo Finance

The Yahoo Finance component queries stock quotes, company profiles, historical market data, financial statements, and news. It returns the selected content as a Markdown report.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| stock_code | string | Yes | `{sys.query}` | Stock code or company name. Use exchange-standard codes when possible. |
| info | boolean | No | true | Output company and quote information. |
| history | boolean | No | false | Output historical market data. |
| count | boolean | No | false | Include share-count statistics. |
| financials | boolean | No | false | Output earnings dates and other financial calendar events returned by Yahoo Finance. |
| income_stmt | boolean | No | false | Include annual and quarterly income statements. |
| balance_sheet | boolean | No | false | Output balance sheet and quarterly balance sheet. |
| cash_flow_statement | boolean | No | false | Output cash flow statement and quarterly cash flow statement. |
| news | boolean | No | true | Output related news. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Stock Code | AAPL |
| Info | true |
| History | false |
| Count | false |
| Financials | false |
| Income Statement | false |
| Balance Sheet | false |
| Cash Flow Statement | false |
| News | true |

#### Output Result

The output `report` is a Markdown report containing the selected financial information. Insert `report` into a downstream Agent prompt to generate a market overview or explain indicators.

### WenCai
WenCai is used to screen financial data such as stocks, indices, funds, Hong Kong stocks, U.S. stocks, futures, and other instruments based on natural-language conditions.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | Yes | `{sys.query}` | Stock selection or financial condition, such as "A-shares with P/E ratio below 20". |
| top_n | integer | No | 20 | Maximum number of results. |
| query_type | string | No | stock | Supports `stock`, `zhishu`, `fund`, `hkstock`, `usstock`, `threeboard`, `conbond`, `insurance`, `futures`, `lccp`, and `foreign_exchange`. |

#### Supported Query Types

| Type | Description |
| --- | --- |
| stock | A-share stocks |
| zhishu | Indices |
| fund | Funds |
| hkstock | Hong Kong stocks |
| usstock | U.S. stocks |
| threeboard | NEEQ |
| conbond | Convertible bonds |
| insurance | Insurance |
| futures | Futures |
| lccp | Wealth management products |
| foreign_exchange | Foreign exchange |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| Query | A-shares with P/E ratio below 20 and net profit YoY growth above 20% |
| Top N | 10 |
| Query Type | stock |

#### Output Result

The output contains a financial data list that matches the natural-language screening condition. It can be used for displaying stock selection results, subsequent filtering, or Agent explanation.

:::tip NOTE

Configure the WenCai query service before using this component.

:::

### Datacircle

Datacircle benchmarks GTM APIs, such as email finders, LinkedIn data, phone finders, enrichment, and web search, and lists every plan of each with its price per 1,000 calls and its score out of 100. Use it to find the best or the cheapest provider for a data need. It calls the open [Datacircle API](https://api.datacircle.dev/v1/openapi.json), which needs no API key. See [datacircle.dev](https://datacircle.dev) for every plan.

With no API and no query, it lists every API with its best plan (`GET /apis`). Otherwise it searches the plans (`GET /plans`). When it is added to an Agent as a tool, the node settings are only defaults: the Agent picks the API, the query, and the order for each call.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| query | string | No | `{sys.query}` | Words that must all appear in the provider's or the plan's name, such as a provider's name. |
| api | string | No | Empty | The API whose plans to list, its name or slug, such as `Employee email` or `email-finder`. Leave it and `query` empty to list every API; with a query alone, it searches every API's plans. |
| sort | string | No | score | `score` puts the best plans first, `price` puts the lowest price per 1,000 first, and `provider` sorts by name. |
| top_n | integer | No | 10 | Maximum number of plans, up to 50. |

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| API | email-finder |
| Sort by | price |
| Top N | 5 |

#### Output Result

The output lists the plans found, each with its provider, plan, score, price per 1,000, and a link to its page on datacircle.dev, or every API with its best plan. It can be summarized by the Agent or passed to subsequent nodes.

## Communication and External Systems

### Email

The Email component sends HTML emails through SMTP. Configure the recipients, CC recipients, subject, and email body in the component.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| to_email | string | Yes | `{sys.query}` | Recipient email address. |
| cc_email | string | No | Empty | CC email addresses. Separate multiple addresses with English commas. |
| content | string | No | Empty | Email body, sent as HTML content. |
| subject | string | No | Empty | Email subject. |
| smtp_server | string | Yes | Empty | SMTP server address. |
| smtp_port | integer | No | 465 | SMTP port. Port 465 uses SSL, and other ports use STARTTLS. |
| email | string | Yes | Empty | Sender email address. |
| smtp_username | string | No | Empty | SMTP login account. If empty, the sender email address is used. |
| password | string | Yes | Empty | SMTP authorization code or password. |
| sender_name | string | No | Empty | Sender display name. |

:::tip NOTE

Although some SMTP fields are displayed as optional in the UI, a valid SMTP service address, sender account, and authentication information must be provided before sending email.

:::

#### Configuration Example

| Configuration Item | Example Value |
| --- | --- |
| To Email | receiver@example.com |
| CC Email | Leave blank (optional) |
| Content | `<p>This is a test email sent by RAGFlow.</p>` |
| Subject | RAGFlow email tool test |
| SMTP Server | `<your SMTP server>` |
| SMTP Port | 465 |
| Email | `<your sender email>` |
| SMTP Username | Leave blank to use the sender email |
| Password | `<your SMTP authorization code or password>` |
| Sender Name | Leave blank (optional) |

#### Output Result

The output contains sending status and error information. `success` being `true` means the email was sent successfully. If sending fails, check the SMTP address, account, password, and recipient.

![Email](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/email.jpg)

### MCP tools

MCP connects an Agent to tools provided by a configured MCP server. Add MCP tools through the **Agent** component's tool selector; they are not a standalone HTTP Request node.

1. Open **Integrations > MCP > Add MCP**, enter the server URL and authentication, refresh **Tools available**, and click **Save**. See [Connect an external MCP server](../../../develop/mcp/connect_an_external_mcp_to_ragflow.md).
2. Open the **Agent** component, use its tool selector to choose the server, and select the tools to expose.
3. Describe when to use those tools in **System prompt**, then run a small test task.

The running user must have permission to use the selected server. Tool arguments and results follow each server's tool schema; downstream Agent output remains the Agent's response. If a call fails, check server access, authentication, and required arguments.

### Famulor

Famulor is a Voice AI platform (AgentOS: One AI agent. Every channel.). The Famulor tool lets an Agent or a workflow read a Famulor workspace through the [Famulor Platform API v1](https://docs.famulor.io): assistants, calls and their transcripts, campaigns, leads, phone numbers, knowledge bases, voices, conversation history, the account, and the balance. It is available as an Agent tool, under **Communication** in the Agent tool selector, and as a standalone **Famulor** component.

The model chooses an operation by name. It never supplies a URL or an HTTP method, so only the curated operations below can be called. Write operations change data, and `create_call` places a real outbound phone call. They are refused unless **Allow write actions** is turned on for the node, which is off by default.

1. In Famulor, open [app.famulor.io](https://app.famulor.io) and create an API key. It starts with `fam_`.
2. Add **Famulor** to an Agent's tools, or add the **Famulor** component to the canvas, and paste the key into **API Key**.
3. Pick a default **Operation**, or leave `list_operations` so the Agent discovers the operations itself.

More Famulor integrations: [github.com/Famulor-SI](https://github.com/Famulor-SI) and [famulor.io](https://www.famulor.io).

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| api_key | string | Yes | Empty | Famulor API key. It is cleared when the workflow is exported. |
| operation | string | No | `list_operations` | Default operation. A model call can choose another operation. The standalone component offers every operation except `create_lead`, `add_campaign_leads`, and `update_campaign_lead`, whose payload only an Agent's model supplies. |
| id | string | No | Empty | Prefills the argument when a call leaves it blank. Resource id for `get_*` operations, or the campaign id for the campaign lead operations. |
| lead_id | string | No | Empty | Campaign lead id for `get_campaign_lead` and `update_campaign_lead`. |
| assistant_id | string | No | Empty | Assistant id, required for `create_call`. |
| to_number | string | No | Empty | Destination number in E.164 format for `create_call`. |
| search | string | No | Empty | Free-text search for `list_calls`, `list_leads`, `list_voices`, and `list_history`. |
| top_n | integer | No | 20 | Default maximum number of items for list operations (1-200). |
| allow_write_actions | boolean | No | `false` | Allows `create_lead`, `add_campaign_leads`, `update_campaign_lead`, and `create_call`. |

#### Supported Operations

| Operation | API v1 call | Description |
| --- | --- | --- |
| `list_operations` | none | Lists the supported operations and their arguments. |
| `get_account` | `GET /me` | Current credential, workspace, and plan. |
| `get_balance` | `GET /balance` | Minutes and credits balance. |
| `list_assistants`, `get_assistant` | `GET /assistants`, `GET /assistants/{id}` | Voice assistants. |
| `list_calls`, `get_call` | `GET /calls`, `GET /calls/{id}` | Calls; one call includes its transcript and summary. |
| `list_campaigns`, `get_campaign` | `GET /campaigns`, `GET /campaigns/{id}` | Campaigns. |
| `list_campaign_leads`, `get_campaign_lead` | `GET /campaigns/{id}/leads`, `GET /campaigns/{id}/leads/{leadId}` | Leads of a campaign. |
| `list_leads` | `GET /leads` | Audience contacts. |
| `list_phone_numbers`, `get_phone_number` | `GET /phone-numbers`, `GET /phone-numbers/{id}` | Phone numbers. |
| `list_knowledge_bases`, `get_knowledge_base` | `GET /knowledge-bases`, `GET /knowledge-bases/{id}` | Knowledge bases. |
| `list_voices` | `GET /voices` | Available voices. |
| `list_history` | `GET /history` | Conversation history across channels. |
| `create_lead` (write) | `POST /leads` | Creates an Audience contact. Needs `phone` or `email`. |
| `add_campaign_leads` (write) | `POST /campaigns/{id}/leads` | Adds leads to a campaign without starting it. |
| `update_campaign_lead` (write) | `PATCH /campaigns/{id}/leads/{leadId}` | Updates one lead of a campaign. |
| `create_call` (write) | `POST /calls` | Places a real outbound phone call. Needs `assistant_id` and `to_number`. |

#### Output Result

The tool returns a JSON object with the `operation`, the HTTP `status`, the response `data`, and `meta` (pagination) when the API sends it. `_ERROR` is set when the call could not be completed: the API key is missing, a write operation is disabled, an argument is missing or invalid, or the API returned an error. Redirects are not followed, and the API key is removed from the output if a response echoes it.

### OneCLI

OneCLI lets an Agent call an API that needs a key without the key being stored in RAGFlow or shown to the model. The Agent sends an ordinary HTTPS request, the request goes through the [OneCLI](https://onecli.sh) gateway, and the gateway adds the credential from your OneCLI vault. OneCLI is available only as an Agent tool: add it through the **Agent** component's tool selector, under **Developer**.

The tool holds the token of a OneCLI *agent session*, not an API key. A session names the vault services the Agent may use and has an end time. Ending or pausing the session in OneCLI stops the tool's calls without any change in RAGFlow.

1. In OneCLI, add the API's key to a vault as a service, start an agent session that includes the service, and copy the session token. It starts with `oc_agent_`.
2. Open the **Agent** component, add **OneCLI** in its tool selector, and paste the token into **Session token**.
3. In **System prompt**, describe which API to call and when, then run a small test task.

#### Parameter Description

| Field | Type | Required | Default Value | Description |
| --- | --- | --- | --- | --- |
| api_key | string | Yes | Empty | The agent session's token, shown as **Session token**. It is cleared when the Agent is exported. |
| api_url | string | No | Empty | Address of the OneCLI API, shown as **OneCLI API URL**. Leave blank for OneCLI Cloud; for a self-hosted OneCLI, enter its API address. |

The Agent supplies these arguments on each call:

| Argument | Type | Required | Description |
| --- | --- | --- | --- |
| url | string | Yes | Full `https://` address of the API call, with any query string. |
| method | string | No | `GET` (default), `POST`, `PUT`, `PATCH`, `DELETE`, or `HEAD`. |
| headers | string | No | Extra request headers, as the text of a JSON object such as `{"Accept": "application/json"}`. `Authorization`, `Cookie`, and `Host` are refused, because the gateway sets the credential. |
| body | string | No | Request body, up to 1 MB. Sent as `application/json` unless `headers` sets `Content-Type`. |
| service_id | string | No | Which service to use when several of the session's services serve the same host. Set it to an id listed in the `multiple_services` answer. |

#### Output Result

The tool returns a JSON object with the HTTP `status` and the response `body` as text. A redirect is not followed: its `status` and `location` are returned. A body longer than 100,000 bytes is cut and marked `truncated`; binary content is described, not returned. An error status from the API itself, such as `404`, is returned as `status` and `body` for the Agent to read.

`_ERROR` is set when the tool could not complete the call: the token is missing or is not a session token, the session has ended or is paused, the gateway refused the call, or the network failed. A refusal for a host that has no service in the session carries a link where a person can add one. When several of the session's services serve the same host, `body` lists them and the Agent calls again with one of their ids as `service_id`.

`_ERROR` does not always mean that nothing happened. If the answer is lost or times out after the request was sent, the API may already have carried it out. Check the outcome before repeating a call that creates or changes something.

#### Security boundaries

- The API call itself must use HTTPS, and it is sent once, without retries or redirects.
- The session token is sent only to the OneCLI API and gateway, is not part of the arguments the model sees, and is removed from the tool's output.
- The OneCLI API and gateway must use HTTPS when they are at a public address. Plain `http://` is accepted only for a self-hosted OneCLI at a private or local address, where the session token travels unencrypted inside that network.
- An API that echoes request headers in its response returns the injected credential to the Agent. Give a session only the services that Agent needs.
- A self-hosted OneCLI on a private network address is blocked by default, like any private address. Set `ALLOW_ANY_HOST=1` in `docker/.env` to allow it.

### HTTP Request

The HTTP Request component calls external HTTP APIs, allowing business systems, third-party services, or self-built APIs to be connected to Agent workflows.

#### Configuration

| Setting | Description |
| --- | --- |
| Url | API address. Insert canvas variables as needed. |
| Method | Select GET, POST, or PUT. |
| Timeout | Request timeout in seconds. Defaults to `60`. |
| Headers | Request headers as a JSON object. |
| Proxy | Optional proxy address. |
| Clean HTML | Remove HTML markup from the response. |
| Parameter | Click `+` to add request parameters and set their values using constants or variables. |

To add a parameter, click **+** beside **Parameter**. In **Variable settings**, enter the **Key**, then select a **Variable** or enter a constant using **Type** and **Value**. Click **Confirm** to add it. The example below sends `topic=ragflow` as a string constant.

![HTTP Request parameter settings](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/http_request_parameter_settings.jpg)

#### Configuration Example

| Setting | Example Value |
| --- | --- |
| Url | `https://httpbin.org/get` |
| Method | GET |
| Timeout | 60 |
| Headers | `{}` |
| Parameter | `topic` = `ragflow` |

#### Output Result

The `result` output contains the response body as text. Pass the text to an Agent for summarization, or parse a JSON response body before accessing its fields.

If a URL is rejected, the output can contain `_ERROR` with a null `result`. Check for errors before consuming the response. Other request failures can surface as component execution errors.

#### Example: request, response, and next step

Connect **Begin → HTTP Request → Message**. Set **URL** to `https://httpbin.org/get`, **Method** to GET, and add a parameter named `topic` with the fixed value `ragflow`.

If the service is accessible from the server, its JSON response body includes:

```json
{"args": {"topic": "ragflow"}}
```

The component returns that body as the string `result`. In **Message**, insert HTTP Request's `result` to display it. To use only `args.topic`, first parse `result` in a Code component. If the test returns `_ERROR`, resolve that failure before consuming the result.

![HTTP Request](https://raw.githubusercontent.com/infiniflow/ragflow-docs/main/images/http_request.jpg)

## Content Generation and Automation

### Document Generator (DocGenerator)

The Document Generator component outputs Markdown content as PDF, DOCX, TXT, Markdown, or HTML files, and stores the generated files in Agent attachment storage.

#### Parameter Description

| Field                            | Type    | Required | Default Value | Description                                                                                       |
|----------------------------------|---------|----------|---------------|---------------------------------------------------------------------------------------------------|
| content                          | string  | Yes      | Empty         | Markdown content to generate. Upstream outputs can be referenced.                                 |
| output_format                    | string  | Yes      | pdf           | Output format: `pdf`, `docx`, `txt`, `markdown`, or `html`.                                       |
| filename                         | string  | No       | Empty         | File name. If empty, it is generated automatically, and illegal file name characters are cleaned. |
| header_text                      | string  | No       | Empty         | Header text. Applies to PDF/DOCX.                                                                 |
| footer_text                      | string  | No       | Empty         | Footer text. Applies to PDF/DOCX.                                                                 |
| watermark_text                   | string  | No       | Empty         | Watermark text. Available for PDF, DOCX, and HTML.                       |
| add_page_numbers                 | boolean | No       | true          | Whether to add page numbers. Mainly used for PDF/DOCX.                                            |
| add_timestamp                    | boolean | No       | true          | Whether to add generation time.                                                                   |
| font_size                        | number  | No       | 12            | Font size, which must be greater than or equal to 12.                                             |

#### Configuration Example

| Configuration Item                                              | Example Value          |
|-----------------------------------------------------------------|------------------------|
| Content                                                         | `# RAGFlow Agent` |
| Output Format                                                   | pdf                    |
| Filename                                                        | ragflow-agent-test.pdf |
| Header Text                                                     | RAGFlow                |
| Footer Text                                                     | Internal Test          |
| Watermark Text                                                  | DRAFT                  |
| Add Page Numbers                                                | true                   |
| Add Timestamp                                                   | true                   |
| Font Size                                                       | 12                     |

#### Output Result

Use `download` to display the generated file in a Message. The other outputs identify the file and describe its name, type, and size.

#### Example: generate a downloadable PDF

1. Connect **Begin → Document Generator → Message**. Begin needs no additional inputs.
2. In Document Generator, set **Content** to `# Sample report`, **Output Format** to **PDF**, and **Filename** to `sample-report.pdf`. Keep the other settings at their defaults.
3. In Message, open the variable selector and insert Document Generator's `download` output.
4. Save and click **Run**. The conversation should show a downloadable file named `sample-report.pdf`; open it to check that it contains the heading Sample report.
