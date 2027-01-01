//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package tool

import (
	"fmt"
	"maps"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"ragflow/internal/agent/runtime"

	einotool "github.com/cloudwego/eino/components/tool"
)

// Factory builds a tool instance by DSL / Agent-visible name and
// optional node-level configuration. The config map belongs to the
// Agent node / DSL, not to the model-emitted function-call args.
type Factory func(params map[string]any) (einotool.BaseTool, error)

var registry = map[string]Factory{
	"akshare":                    buildAkShareTool,
	"anysearch_discover":         buildAnySearchDiscoverTool,
	"anysearch_extract":          buildAnySearchExtractTool,
	"anysearch_search":           buildAnySearchTool,
	"arxiv":                      buildArxivTool,
	"automatio":                  buildAutomatioTool,
	"bgpt":                       buildBGPTTool,
	"battle_training":            buildBattleTrainingTool,
	"code_exec":                  noConfig("code_exec", func() einotool.BaseTool { return NewCodeExecTool() }),
	"crawler":                    noConfig("crawler", func() einotool.BaseTool { return NewCrawlerTool() }),
	"datacircle":                 buildDatacircleTool,
	"dataset_navigation_by_tree": noConfig("dataset_navigation_by_tree", func() einotool.BaseTool { return NewDatasetNavigationByTree() }),
	"hybrid_search":              noConfig("hybrid_search", func() einotool.BaseTool { return NewAgenticSearchTool(toolHybridSearch) }),
	"vector_search":              noConfig("vector_search", func() einotool.BaseTool { return NewAgenticSearchTool(toolVectorSearch) }),
	"bm25_search":                noConfig("bm25_search", func() einotool.BaseTool { return NewAgenticSearchTool(toolBM25Search) }),
	"wiki_query":                 noConfig("wiki_query", func() einotool.BaseTool { return NewWikiQueryTool() }),
	"deepl":                      buildDeepLTool,
	"duckduckgo":                 buildDuckDuckGoTool,
	"email":                      buildEmailTool,
	"exa":                        buildExaTool,
	"execute_sql":                buildExeSQLTool,
	"famulor":                    buildFamulorTool,
	"exesql":                     buildExeSQLTool,
	"gainflow":                   buildGainflowTool,
	"github":                     buildGitHubTool,
	"google":                     buildGoogleTool,
	"google_scholar":             buildGoogleScholarTool,
	"google_scholar_search":      buildGoogleScholarTool,
	"jin10":                      noConfig("jin10", func() einotool.BaseTool { return NewJin10Tool() }),
	"keenable":                   buildKeenableTool,
	"octen":                      buildOctenTool,
	"onecli":                     buildOneCLITool,
	"perplexity":                 buildPerplexityTool,
	"pubmed":                     buildPubMedTool,
	"qweather":                   buildQWeatherTool,
	"querit":                     buildQueritTool,
	"querit_contents":            buildQueritContentsTool,
	"querit_search":              buildQueritTool,
	"retrieval":                  buildRetrievalTool,
	"search_my_dataset":          buildRetrievalTool,
	"search_my_dateset":          buildRetrievalTool,
	"scrapedo_extract":           buildScrapeDoExtractTool,
	"search1api":                 buildSearch1APITool,
	"search1api_crawl":           buildSearch1APICrawlTool,
	"searchapi":                  buildSearchAPITool,
	"searxng":                    buildSearXNGTool,
	"serpwiz":                    buildSerpWizTool,
	"sofya":                      buildSofyaTool,
	"specstream":                 buildSpecStreamTool,
	"specstream_extract":         buildSpecStreamExtractTool,
	"tavily":                     buildTavilyTool,
	"tavily_extract":             buildTavilyExtractTool,
	"tinyfish":                   buildTinyFishSearchTool,
	"tushare":                    buildTushareTool,
	"wencai":                     buildWencaiTool,
	"web_crawler":                noConfig("web_crawler", func() einotool.BaseTool { return NewCrawlerTool() }),
	"wikipedia":                  buildWikipediaTool,
	"wikipedia_search":           buildWikipediaTool,
	"yahoo_finance":              buildYahooFinanceTool,
	"youcom":                     buildYouComTool,
}

// canvasToolNames maps lower-cased Canvas component names to the canonical
// registry keys used by the Go Agent tool layer. Canvas preserves component
// names such as "CodeExec" and "GoogleScholar", while the tool registry uses
// snake_case names for several tools.
var canvasToolNames = map[string]string{
	"anysearchdiscover": "anysearch_discover",
	"anysearchextract":  "anysearch_extract",
	"anysearchsearch":   "anysearch_search",
	"automatiosearch":   "automatio",
	"automatio_search":  "automatio",
	"battletraining":    "battle_training",
	"codeexec":          "code_exec",
	"exasearch":         "exa",
	"exa_search":        "exa",
	"gainflowsearch":    "gainflow",
	"gainflow_search":   "gainflow",
	"googlescholar":     "google_scholar",
	"keenablesearch":    "keenable",
	"octensearch":       "octen",
	"octen_search":      "octen",
	"onecli_request":    "onecli",
	"oneclirequest":     "onecli",
	"perplexitysearch":  "perplexity",
	"queritcontents":    "querit_contents",
	"queritsearch":      "querit_search",
	"scrapedoextract":   "scrapedo_extract",
	"search1apicrawl":   "search1api_crawl",
	"search1apisearch":  "search1api",
	"searchapisearch":   "searchapi",
	"serpwizsearch":     "serpwiz",
	"serpwiz_search":    "serpwiz",
	"sofyasearch":       "sofya",
	"specstreamextract": "specstream_extract",
	"specstreamsearch":  "specstream",
	"tavilyextract":     "tavily_extract",
	"tavilysearch":      "tavily",
	"tinyfishsearch":    "tinyfish",
	"tinyfish_search":   "tinyfish",
	"yahoofinance":      "yahoo_finance",
	"youcomsearch":      "youcom",
}

func noConfig(name string, fn func() einotool.BaseTool) Factory {
	return func(params map[string]any) (einotool.BaseTool, error) {
		if len(params) != 0 {
			return nil, fmt.Errorf("agent tool: tool %q does not accept node-level params", name)
		}
		return fn(), nil
	}
}

// retrievalRegistryKeys lists every registry key whose factory is
// buildRetrievalTool, so DSL metadata handling does not depend on which
// alias the canvas used.
var retrievalRegistryKeys = map[string]struct{}{
	"retrieval":         {},
	"search_my_dataset": {},
	"search_my_dateset": {},
}

// RetrievalFunctionName returns the model-facing name of a Canvas retrieval
// tool, including its historical default, or "" for other components.
func RetrievalFunctionName(component, function string) string {
	if _, ok := retrievalRegistryKeys[normalizeToolName(component)]; !ok {
		return ""
	}
	if strings.TrimSpace(function) == "" {
		return retrievalToolName
	}
	return function
}

// BuildByName resolves a tool name into an Eino BaseTool.
func BuildByName(name string, params map[string]any) (einotool.BaseTool, error) {
	key := normalizeToolName(name)
	if key == "" {
		return nil, fmt.Errorf("agent tool: empty tool name")
	}
	factory, ok := registry[key]

	var componentKey string
	if params != nil {
		if componentName, _ := params["component_name"].(string); componentName != "" {
			componentKey = normalizeToolName(componentName)
		}
	}

	if !ok {
		// Canvas DSLs often give each retrieval instance a unique
		// function_name while keeping the component_name as "Retrieval".
		// Fall back to the component_name when the agent-visible name is
		// not itself a registered tool.
		if componentKey != "" {
			factory, ok = registry[componentKey]
			key = componentKey
		}
		if !ok {
			return nil, fmt.Errorf("agent tool: unsupported tool %q", name)
		}
	} else if componentKey != "" && componentKey != key {
		// The agent-visible name matches a registered tool, but the DSL
		// says this node is a different component (e.g., a Retrieval
		// instance whose function_name collides with "wikipedia"). Trust
		// the component_name so we build the intended tool, not the
		// registered one the function_name happens to match.
		if altFactory, altOk := registry[componentKey]; altOk {
			factory = altFactory
			key = componentKey
		}
	}
	if factory == nil {
		return nil, fmt.Errorf("agent tool: nil factory for %q", name)
	}
	if err := ValidateSearchFilters(params, false); err != nil {
		return nil, runtime.NewUserFacingError(fmt.Sprintf("agent tool %s: %s", name, err))
	}
	// component_name, function_name and description are DSL metadata, not
	// constructor arguments for most tools. Strip them before handing the
	// params to the factory; keep function_name/description only for
	// retrieval so each instance can advertise its DSL-defined name. All
	// registered retrieval aliases count — a DSL using function_name
	// "search_my_dataset" resolves to that registry key, not "retrieval".
	cleanParams := params
	if cleanParams != nil {
		cleanParams = maps.Clone(cleanParams)
		delete(cleanParams, "component_name")
		if _, isRetrieval := retrievalRegistryKeys[key]; !isRetrieval {
			delete(cleanParams, "function_name")
			delete(cleanParams, "description")
		}
	}
	return factory(cleanParams)
}

// BuildAll resolves a list of tool names into Eino BaseTool instances.
// perToolParams is keyed by the Agent-visible tool name.
func BuildAll(names []string, perToolParams map[string]map[string]any) ([]einotool.BaseTool, error) {
	if len(names) == 0 {
		return nil, nil
	}
	// Count how many listed tools resolve to each registry key, so a tool
	// that shares its key with another listed tool keeps its own params.
	canonicalCount := make(map[string]int, len(names))
	for _, name := range names {
		canonicalCount[normalizeToolName(name)]++
	}
	tools := make([]einotool.BaseTool, 0, len(names))
	for _, name := range names {
		var params map[string]any
		if perToolParams != nil {
			canonical := normalizeToolName(name)
			lower := strings.ToLower(strings.TrimSpace(name))
			// Canvas DSL extraction keys object params by the lower-cased
			// component name, and callers may also key them by the Go
			// registry name.
			lookup := []string{canonical, lower, name}
			if canonicalCount[canonical] > 1 {
				// Two listed tools such as function_name "tinyfish" and
				// "tinyfish_search" share a registry key: prefer each
				// instance's own map so they do not share settings.
				lookup = []string{name, lower, canonical}
			}
			for _, key := range lookup {
				if params = perToolParams[key]; params != nil {
					break
				}
			}
		}
		t, err := BuildByName(name, params)
		if err != nil {
			return nil, err
		}
		tools = append(tools, t)
	}
	return tools, nil
}

// normalizeToolName returns the canonical registry key for a DSL or Agent
// tool name. It lower-cases ordinary names and translates Canvas component
// names whose spelling differs from the Go registry key.
func normalizeToolName(name string) string {
	key := strings.ToLower(strings.TrimSpace(name))
	if canonical, ok := canvasToolNames[key]; ok {
		return canonical
	}
	return key
}

func buildAkShareTool(params map[string]any) (einotool.BaseTool, error) {
	topN := defaultAkShareTopN
	if len(params) != 0 {
		for key := range params {
			if key != "top_n" {
				return nil, fmt.Errorf("agent tool: tool %q only accepts node-level param top_n", "akshare")
			}
		}
		if v, ok := intParam(params, "top_n"); ok {
			topN = v
		}
		if topN <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "akshare")
		}
	}
	return NewAkShareToolWithTopN(nil, topN), nil
}

func buildArxivTool(params map[string]any) (einotool.BaseTool, error) {
	topN := defaultArxivTopN
	sortBy := defaultArxivSortBy
	if v, ok := intParam(params, "top_n"); ok {
		topN = v
	}
	if topN <= 0 {
		return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "arxiv")
	}
	if v, ok := stringParam(params, "sort_by"); ok {
		sortBy = v
	}
	if !ArxivSortBySupported(sortBy) {
		return nil, fmt.Errorf("agent tool: tool %q has unsupported sort_by %q", "arxiv", sortBy)
	}
	return NewArxivToolWithParams(nil, topN, sortBy), nil
}

func buildAutomatioTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := automatioDefaults{}
	apiKey := ""
	err := applyNodeParamRules(automatioProvider, params, []nodeParamRule{
		stringNodeParam("api_key", &apiKey, false, false),
		stringNodeParam("query", &defaults.Query, false, true),
		stringNodeParam("country", &defaults.Country, true, false),
		stringNodeParam("language", &defaults.Language, true, false),
		boundedIntNodeParam("top_n", 1, automatioMaxResults, &defaults.TopN),
	})
	if err != nil {
		return nil, err
	}
	return newAutomatioTool(nil, apiKey, defaults), nil
}

func buildBattleTrainingTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := battleTrainingDefaults{}
	operation, ok := nodeOperationParam(params, battleTrainingOperations)
	if !ok {
		return nil, fmt.Errorf("agent tool: tool %q requires operation to be ladder, bot, matches, live, or blank for the default", "battle_training")
	}
	defaults.Operation = operation
	if value, ok := params["bot_name"]; ok && value != nil {
		botName, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param bot_name", "battle_training")
		}
		defaults.BotName = strings.TrimSpace(botName)
	}
	limit, err := nodeLimitParam(params, "battle_training", battleTrainingMaxLimit)
	if err != nil {
		return nil, err
	}
	defaults.Limit = limit
	return newBattleTrainingTool(nil, defaults), nil
}

func buildBGPTTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := bgptParams{}
	if value, ok := params["api_key"]; ok {
		apiKey, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "bgpt")
		}
		defaults.APIKey = apiKey
	}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if text, isString := value.(string); isString {
			parsed, err := strconv.Atoi(strings.TrimSpace(text))
			topN, valid = parsed, err == nil
		}
		if !valid || topN <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "bgpt")
		}
		defaults.TopN = topN
	}
	if value, ok := params["days_back"]; ok && value != nil && value != "" {
		daysBack, valid := strictInt(value)
		if !valid || daysBack <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param days_back", "bgpt")
		}
		defaults.DaysBack = daysBack
	}
	return newBGPTTool(nil, defaults), nil
}

func buildExeSQLTool(params map[string]any) (einotool.BaseTool, error) {
	conn, err := decodeExeSQLConnParams(params)
	if err != nil {
		return nil, err
	}
	return NewExeSQLTool(conn), nil
}

func buildEmailTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := emailParams{SMTPPort: 465}
	stringFields := map[string]*string{
		"smtp_server":   &defaults.SMTPServer,
		"email":         &defaults.Email,
		"smtp_username": &defaults.SMTPUsername,
		"password":      &defaults.Password,
		"sender_name":   &defaults.SenderName,
		"to_email":      &defaults.ToEmail,
		"cc_email":      &defaults.CCEmail,
		"content":       &defaults.Content,
		"subject":       &defaults.Subject,
	}
	for key, destination := range stringFields {
		value, exists := params[key]
		if !exists {
			continue
		}
		text, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param %s", "email", key)
		}
		*destination = text
	}
	if value, exists := params["smtp_port"]; exists {
		port, valid := strictInt(value)
		if text, isString := value.(string); isString {
			parsed, err := strconv.Atoi(strings.TrimSpace(text))
			port, valid = parsed, err == nil
		}
		if !valid || port <= 0 || port > 65535 {
			return nil, fmt.Errorf("agent tool: tool %q requires integer node-level param smtp_port in [1, 65535]", "email")
		}
		defaults.SMTPPort = port
	}
	return newEmailTool(defaults), nil
}

func buildDuckDuckGoTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := duckduckgoParams{}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "duckduckgo")
		}
		defaults.TopN = topN
	}
	if value, ok := params["channel"]; ok {
		channel, valid := value.(string)
		if !valid || (channel != "text" && channel != "general" && channel != "news") {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported channel %q", "duckduckgo", channel)
		}
		defaults.Channel = normalizeDuckDuckGoChannel(channel)
	}
	return newDuckDuckGoTool(nil, defaults), nil
}

func buildGoogleTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := googleParams{}
	if v, ok := stringParam(params, "api_key"); ok {
		defaults.APIKey = v
	}
	if v, ok := stringParam(params, "country"); ok {
		defaults.Country = v
	}
	if v, ok := stringParam(params, "language"); ok {
		defaults.Language = v
	}
	if v, ok := stringParam(params, "q"); ok {
		defaults.Q = v
	}
	if v, ok := intParam(params, "start"); ok {
		defaults.Start = v
	}
	if v, ok := intParam(params, "num"); ok {
		defaults.Num = v
	}
	return NewGoogleToolWithDefaults(nil, defaults), nil
}

func buildGitHubTool(params map[string]any) (einotool.BaseTool, error) {
	topN := defaultGitHubTopN
	if raw, exists := params["top_n"]; exists {
		value, ok := intParam(params, "top_n")
		if !ok {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "github")
		}
		if decimal, ok := raw.(float64); ok && math.Trunc(decimal) != decimal {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "github")
		}
		topN = value
	}
	if topN <= 0 {
		return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "github")
	}
	if topN > maxGitHubTopN {
		return nil, fmt.Errorf("agent tool: tool %q requires node-level param top_n to be at most %d", "github", maxGitHubTopN)
	}
	return NewGitHubToolWithDefaults(nil, githubParams{TopN: topN}), nil
}

func buildGoogleScholarTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := googleScholarParams{}
	if v, ok := stringParam(params, "query"); ok {
		defaults.Query = v
	}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "google_scholar")
		}
		defaults.TopN = topN
	}
	if value, ok := params["sort_by"]; ok {
		sortBy, valid := value.(string)
		if !valid || (sortBy != "date" && sortBy != "relevance") {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported sort_by %q", "google_scholar", sortBy)
		}
		defaults.SortBy = sortBy
	}
	if value, ok := params["year_low"]; ok && value != nil {
		yearLow, valid := strictInt(value)
		if !valid || yearLow <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param year_low", "google_scholar")
		}
		defaults.YearLow = yearLow
	}
	if value, ok := params["year_high"]; ok && value != nil {
		yearHigh, valid := strictInt(value)
		if !valid || yearHigh <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param year_high", "google_scholar")
		}
		defaults.YearHigh = yearHigh
	}
	if v, ok := boolParam(params, "patents"); ok {
		defaults.Patents = &v
	}
	if value, ok := params["patents"]; ok {
		if _, valid := value.(bool); !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires boolean node-level param patents", "google_scholar")
		}
	}
	return NewGoogleScholarToolWithDefaults(nil, defaults), nil
}

func buildPubMedTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := pubmedParams{}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "pubmed")
		}
		defaults.TopN = topN
	}
	if value, ok := params["email"]; ok {
		email, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param email", "pubmed")
		}
		defaults.Email = email
	}
	return NewPubMedToolWithDefaults(nil, defaults), nil
}

func buildRetrievalTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := retrievalArgs{}

	if v, ok := stringParam(params, "function_name"); ok {
		defaults.FunctionName = v
	}
	if v, ok := stringParam(params, "description"); ok {
		defaults.Description = v
	}

	if ids, ok, err := stringSliceParam(params, "dataset_ids"); err != nil {
		return nil, fmt.Errorf("agent tool: retrieval config: %w", err)
	} else if ok {
		defaults.DatasetIDs = ids
	}
	if ids, ok, err := stringSliceParam(params, "kb_ids"); err != nil {
		return nil, fmt.Errorf("agent tool: retrieval config: %w", err)
	} else if ok {
		defaults.KBIDs = ids
		if len(defaults.DatasetIDs) == 0 {
			defaults.DatasetIDs = ids
		}
	}
	if ids, ok, err := stringSliceParam(params, "memory_ids"); err != nil {
		return nil, fmt.Errorf("agent tool: retrieval config: %w", err)
	} else if ok {
		defaults.MemoryIDs = ids
	}
	if v, ok := stringParam(params, "user_id"); ok {
		defaults.UserID = v
	}
	if v, ok := intParam(params, "top_n"); ok {
		defaults.TopN = v
	}
	if raw, exists := params["rerank_candidates_count"]; exists {
		value, ok := strictInt(raw)
		if !ok || value <= 0 {
			return nil, fmt.Errorf("agent tool: retrieval tool requires positive integer node-level param rerank_candidates_count")
		}
		defaults.RerankCandidatesCount = value
	}
	if raw, exists := params["top_k"]; exists {
		value, ok := strictInt(raw)
		if !ok || value <= 0 {
			return nil, fmt.Errorf("agent tool: retrieval tool requires positive integer node-level param top_k")
		}
		defaults.TopK = value
	}
	if v, ok := boolParam(params, "highlight"); ok {
		defaults.Highlight = boolPtr(v)
	}
	if v, ok := floatParam(params, "similarity_threshold"); ok {
		defaults.SimilarityThreshold = &v
	}
	if v, ok := floatParam(params, "keywords_similarity_weight"); ok {
		if v < 0 || v > 1 {
			return nil, fmt.Errorf("agent tool: retrieval tool requires node-level param keywords_similarity_weight in [0,1]")
		}
		defaults.KeywordsSimilarityWeight = &v
	}
	if value, ok := params["empty_response"]; ok {
		emptyResponse, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("agent tool: retrieval tool requires string node-level param empty_response")
		}
		defaults.EmptyResponse = emptyResponse
	}
	if value, ok := params["rerank_id"]; ok {
		rerankID, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("agent tool: retrieval tool requires string node-level param rerank_id")
		}
		defaults.RerankID = rerankID
	}
	if languages, ok, err := stringSliceParam(params, "cross_languages"); err != nil {
		return nil, fmt.Errorf("agent tool: retrieval config: %w", err)
	} else if ok {
		defaults.CrossLanguages = languages
	}
	if value, ok := params["meta_data_filter"]; ok {
		filter, ok := value.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("agent tool: retrieval tool requires object node-level param meta_data_filter")
		}
		defaults.MetaDataFilter = maps.Clone(filter)
	}
	if value, ok := params["retrieval_from"]; ok {
		retrievalFrom, ok := value.(string)
		if !ok || (retrievalFrom != "dataset" && retrievalFrom != "memory") {
			return nil, fmt.Errorf("agent tool: retrieval tool requires retrieval_from to be dataset or memory")
		}
		defaults.RetrievalFrom = retrievalFrom
	}
	return NewRetrievalToolWithDefaults(defaults), nil
}

func buildSearXNGTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := defaultSearXNGParams()
	if value, ok := params["top_n"]; ok {
		topN, valid := parseSearXNGTopN(value)
		if !valid || topN <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "searxng")
		}
		defaults.TopN = topN
	}
	if value, ok := params["searxng_url"]; ok {
		searxngURL, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param searxng_url", "searxng")
		}
		defaults.SearXNGURL = searxngURL
	}
	return newSearXNGToolWithDefaults(nil, defaults), nil
}

func buildWencaiTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := wencaiParams{}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "wencai")
		}
		defaults.TopN = topN
	}
	if value, ok := params["query_type"]; ok {
		queryType, valid := value.(string)
		if !valid || !isWencaiQueryTypeSupported(queryType) {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported query_type %q", "wencai", queryType)
		}
		defaults.QueryType = queryType
	}
	return newWencaiTool(defaults), nil
}

func buildTavilyExtractTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := tavilyExtractParams{}
	if value, ok := params["api_key"]; ok {
		apiKey, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "tavily_extract")
		}
		defaults.APIKey = apiKey
	}
	if value, ok := params["urls"]; ok {
		defaults.URLs = value
	}
	if value, ok := params["extract_depth"]; ok {
		extractDepth, valid := value.(string)
		if !valid || (extractDepth != "basic" && extractDepth != "advanced") {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported extract_depth %q", "tavily_extract", extractDepth)
		}
		defaults.ExtractDepth = extractDepth
	}
	if value, ok := params["format"]; ok {
		format, valid := value.(string)
		if !valid || (format != "markdown" && format != "text") {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported format %q", "tavily_extract", format)
		}
		defaults.Format = format
	}
	return newTavilyExtractTool(nil, nil, defaults), nil
}

func buildTavilyTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := tavilyParams{}
	if value, ok := params["api_key"]; ok {
		apiKey, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "tavily")
		}
		defaults.APIKey = apiKey
	}
	if value, ok := params["search_depth"]; ok {
		searchDepth, valid := value.(string)
		if !valid || (searchDepth != "basic" && searchDepth != "advanced") {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported search_depth %q", "tavily", searchDepth)
		}
		defaults.SearchDepth = searchDepth
	}
	if value, ok := params["max_results"]; ok {
		maxResults, valid := strictInt(value)
		if !valid || maxResults <= 0 || maxResults > 20 {
			return nil, fmt.Errorf("agent tool: tool %q requires integer node-level param max_results within [1, 20]", "tavily")
		}
		defaults.MaxResults = maxResults
	}
	if value, ok := params["days"]; ok {
		days, valid := strictInt(value)
		if !valid || days <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param days", "tavily")
		}
		defaults.Days = days
	}
	if value, ok := params["topic"]; ok {
		topic, valid := value.(string)
		if !valid || (topic != "general" && topic != "news") {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported topic %v", "tavily", value)
		}
		defaults.Topic = topic
	}
	for _, key := range []string{"include_domains", "exclude_domains"} {
		domains, present, err := stringSliceParam(params, key)
		if err != nil {
			return nil, fmt.Errorf("agent tool: tool %q requires string-list node-level param %s: %w", "tavily", key, err)
		}
		if !present {
			continue
		}
		if key == "include_domains" {
			defaults.IncludeDomains = domains
		} else {
			defaults.ExcludeDomains = domains
		}
	}
	for _, key := range []string{"include_answer", "include_raw_content", "include_images", "include_image_descriptions"} {
		value, ok := params[key]
		if !ok {
			continue
		}
		flag, valid := value.(bool)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires boolean node-level param %s", "tavily", key)
		}
		switch key {
		case "include_answer":
			defaults.IncludeAnswer = flag
		case "include_raw_content":
			defaults.IncludeRawContent = flag
		case "include_images":
			defaults.IncludeImages = flag
		case "include_image_descriptions":
			defaults.IncludeImageDescriptions = flag
		}
	}
	return newTavilyTool(nil, nil, defaults), nil
}

func buildQueritTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := queritParams{}
	stringFields := map[string]*string{
		"api_key":    &defaults.APIKey,
		"query":      &defaults.Query,
		"time_range": &defaults.TimeRange,
	}
	for key, destination := range stringFields {
		value, exists := params[key]
		if !exists {
			continue
		}
		text, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param %s", "querit_search", key)
		}
		*destination = text
	}
	if value, exists := params["count"]; exists {
		count, valid := strictInt(value)
		if !valid || count < 1 || count > 100 {
			return nil, fmt.Errorf("agent tool: tool %q requires integer node-level param count within [1, 100]", "querit_search")
		}
		defaults.Count = queritInt(count)
	}
	if value, exists := params["chunks_per_doc"]; exists {
		chunksPerDoc, valid := strictInt(value)
		if !valid || chunksPerDoc < 1 || chunksPerDoc > 3 {
			return nil, fmt.Errorf("agent tool: tool %q requires integer node-level param chunks_per_doc within [1, 3]", "querit_search")
		}
		defaults.ChunksPerDoc = queritInt(chunksPerDoc)
	}
	listFields := map[string]*[]string{
		"site_include":     &defaults.SiteInclude,
		"site_exclude":     &defaults.SiteExclude,
		"country_include":  &defaults.CountryInclude,
		"language_include": &defaults.LanguageInclude,
	}
	for key, destination := range listFields {
		value, exists := params[key]
		if !exists {
			continue
		}
		items, valid := queritStringSlice(value)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string array node-level param %s", "querit_search", key)
		}
		*destination = items
	}
	if !isValidQueritTimeRange(strings.TrimSpace(defaults.TimeRange)) {
		return nil, fmt.Errorf("agent tool: tool %q has invalid node-level param time_range", "querit_search")
	}
	return newQueritTool(nil, nil, defaults, nil), nil
}

// buildQueritContentsTool constructs the Querit Contents tool from canvas params.
func buildQueritContentsTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := queritContentsParams{}
	if value, exists := params["api_key"]; exists {
		apiKey, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", queritContentsToolName)
		}
		defaults.APIKey = apiKey
	}
	if value, exists := params["urls"]; exists {
		defaults.URLs = value
	}
	if value, exists := params["format"]; exists {
		format, valid := value.(string)
		if !valid || (format != "text" && format != "markdown" && format != "html") {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported format %q", queritContentsToolName, format)
		}
		defaults.Format = format
	}
	if value, exists := params["crawl_timeout"]; exists {
		// A cleared numeric form field may be stored as an empty string. Treat it
		// as omitted so the tool constructor applies the documented default.
		if empty, ok := value.(string); !ok || strings.TrimSpace(empty) != "" {
			crawlTimeout, valid := strictInt(value)
			if !valid || crawlTimeout < 1 || crawlTimeout > 60 {
				return nil, fmt.Errorf("agent tool: tool %q requires integer node-level param crawl_timeout within [1, 60]", queritContentsToolName)
			}
			defaults.CrawlTimeout = crawlTimeout
		}
	}
	if value, exists := params["extras_meta"]; exists {
		extrasMeta, valid := value.(bool)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires boolean node-level param extras_meta", queritContentsToolName)
		}
		defaults.ExtrasMeta = extrasMeta
	}
	return newQueritContentsTool(nil, nil, defaults, nil), nil
}

func buildKeenableTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := keenableParams{}
	apiKey := ""
	if value, ok := params["api_key"]; ok {
		var valid bool
		apiKey, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "keenable")
		}
	}
	if value, ok := params["mode"]; ok {
		mode, valid := value.(string)
		if !valid || (mode != "pro" && mode != "realtime") {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported mode %q", "keenable", mode)
		}
		defaults.Mode = mode
	}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "keenable")
		}
		defaults.TopN = topN
	}
	if value, ok := params["site"]; ok {
		site, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param site", "keenable")
		}
		defaults.Site = site
	}
	if defaults.Mode == "realtime" && strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("agent tool: tool %q requires api_key for realtime mode", "keenable")
	}
	return newKeenableTool(nil, nil, apiKey, defaults), nil
}

func buildYouComTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := youComDefaults{}
	apiKey := ""
	if value, ok := params["api_key"]; ok {
		var valid bool
		apiKey, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "youcom")
		}
	}
	if value, ok := params["freshness"]; ok {
		freshness, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param freshness", "youcom")
		}
		normalized := strings.ToLower(strings.TrimSpace(freshness))
		if !slices.Contains(youComFreshnessValues, normalized) {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported freshness %v", "youcom", value)
		}
		defaults.Freshness = normalized
	}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "youcom")
		}
		defaults.TopN = min(topN, youComMaxResults)
	}
	return newYouComTool(nil, apiKey, defaults), nil
}

func buildSofyaTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := sofyaDefaults{}
	apiKey := ""
	if value, ok := params["api_key"]; ok {
		var valid bool
		apiKey, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "sofya")
		}
	}
	if value, ok := params["search_depth"]; ok {
		searchDepth, valid := value.(string)
		if !valid || (searchDepth != "basic" && searchDepth != "snippets") {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported search_depth %v", "sofya", value)
		}
		defaults.SearchDepth = searchDepth
	}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 {
			return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "sofya")
		}
		defaults.TopN = topN
	}
	return newSofyaTool(nil, apiKey, defaults), nil
}

func buildPerplexityTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := perplexityDefaults{}
	apiKey := ""
	if value, ok := params["api_key"]; ok {
		var valid bool
		apiKey, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "perplexity")
		}
	}
	if value, ok := params["search_type"]; ok {
		searchType, valid := value.(string)
		normalized := strings.ToLower(strings.TrimSpace(searchType))
		if !valid || (normalized != "" && !slices.Contains(perplexitySearchTypes, normalized)) {
			return nil, fmt.Errorf("agent tool: tool %q requires search_type to be web, fast, or blank for the default", "perplexity")
		}
		defaults.SearchType = normalized
	}
	if value, ok := params["search_recency_filter"]; ok {
		recency, valid := value.(string)
		normalized := strings.ToLower(strings.TrimSpace(recency))
		if !valid || (normalized != "" && !slices.Contains(perplexityRecencyValues, normalized)) {
			return nil, fmt.Errorf("agent tool: tool %q requires search_recency_filter to be any, hour, day, week, month, year, or blank for the default", "perplexity")
		}
		defaults.SearchRecencyFilter = normalized
	}
	if value, ok := params["search_domain_filter"]; ok {
		domains, err := perplexityDomainFilterArg(value)
		if err != nil {
			return nil, fmt.Errorf("agent tool: tool %q %w", "perplexity", err)
		}
		defaults.SearchDomainFilter = domains
	}
	if value, ok := params["country"]; ok {
		country, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param country", "perplexity")
		}
		defaults.Country = strings.ToUpper(strings.TrimSpace(country))
	}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 || topN > perplexityMaxResults {
			return nil, fmt.Errorf("agent tool: tool %q requires integer node-level param top_n within [1, %d]", "perplexity", perplexityMaxResults)
		}
		defaults.TopN = topN
	}
	return newPerplexityTool(nil, apiKey, defaults), nil
}

func buildExaTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := exaDefaults{}
	if value := params["query"]; value != nil {
		query, ok := value.(string)
		if !ok {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param query", "exa")
		}
		defaults.Query = query
	}
	apiKey := ""
	if value, ok := params["api_key"]; ok {
		var valid bool
		apiKey, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "exa")
		}
	}
	if value, ok := params["search_type"]; ok {
		searchType, valid := value.(string)
		normalized := strings.ToLower(strings.TrimSpace(searchType))
		if !valid || (normalized != "" && !slices.Contains(exaSearchTypes, normalized)) {
			return nil, fmt.Errorf("agent tool: tool %q requires search_type to be auto, lite, or blank for the default", "exa")
		}
		defaults.SearchType = normalized
	}
	for _, key := range []string{"include_domains", "exclude_domains"} {
		entries, present, err := stringSliceParam(params, key)
		if err != nil {
			return nil, fmt.Errorf("agent tool: tool %q requires string-list node-level param %s: %w", "exa", key, err)
		}
		if !present {
			continue
		}
		domains, err := exaDomainsArg(key, entries)
		if err != nil {
			return nil, fmt.Errorf("agent tool: tool %q %w", "exa", err)
		}
		if key == "include_domains" {
			defaults.IncludeDomains = domains
		} else {
			defaults.ExcludeDomains = domains
		}
	}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 || topN > exaMaxResults {
			return nil, fmt.Errorf("agent tool: tool %q requires integer node-level param top_n within [1, %d]", "exa", exaMaxResults)
		}
		defaults.TopN = topN
	}
	return newExaTool(nil, apiKey, defaults), nil
}

type nodeParamRule struct {
	key     string
	skipNil bool
	apply   func(toolName string, value any) error
}

func applyNodeParamRules(toolName string, params map[string]any, rules []nodeParamRule) error {
	for _, rule := range rules {
		value, ok := params[rule.key]
		if !ok || (rule.skipNil && value == nil) {
			continue
		}
		if err := rule.apply(toolName, value); err != nil {
			return err
		}
	}
	return nil
}

func stringNodeParam(key string, dst *string, trim, skipNil bool) nodeParamRule {
	return nodeParamRule{
		key:     key,
		skipNil: skipNil,
		apply: func(toolName string, value any) error {
			text, ok := value.(string)
			if !ok {
				return fmt.Errorf("agent tool: tool %q requires string node-level param %s", toolName, key)
			}
			if trim {
				text = strings.TrimSpace(text)
			}
			*dst = text
			return nil
		},
	}
}

func enumNodeParam(key string, allowed []string, dst *string) nodeParamRule {
	return nodeParamRule{
		key: key,
		apply: func(toolName string, value any) error {
			raw, ok := value.(string)
			normalized := strings.ToLower(strings.TrimSpace(raw))
			if !ok || (normalized != "" && !slices.Contains(allowed, normalized)) {
				return fmt.Errorf("agent tool: tool %q requires %s to be %s, or blank for the default", toolName, key, strings.Join(allowed, ", "))
			}
			*dst = normalized
			return nil
		},
	}
}

func boundedIntNodeParam(key string, minVal, maxVal int, dst *int) nodeParamRule {
	return nodeParamRule{
		key: key,
		apply: func(toolName string, value any) error {
			parsed, ok := strictInt(value)
			if !ok || parsed < minVal || parsed > maxVal {
				return fmt.Errorf("agent tool: tool %q requires integer node-level param %s within [%d, %d]", toolName, key, minVal, maxVal)
			}
			*dst = parsed
			return nil
		},
	}
}

func buildSearchAPITool(params map[string]any) (einotool.BaseTool, error) {
	defaults := searchAPIDefaults{}
	apiKey := ""
	err := applyNodeParamRules("searchapi", params, []nodeParamRule{
		stringNodeParam("api_key", &apiKey, false, false),
		enumNodeParam("time_period", searchAPITimePeriodValues, &defaults.TimePeriod),
		stringNodeParam("country", &defaults.Country, true, false),
		stringNodeParam("language", &defaults.Language, true, false),
		boundedIntNodeParam("top_n", 1, searchAPIMaxResults, &defaults.TopN),
	})
	if err != nil {
		return nil, err
	}
	return newSearchAPITool(nil, apiKey, defaults), nil
}

func buildSerpWizTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := serpWizDefaults{}
	apiKey := ""
	err := applyNodeParamRules(serpWizProvider, params, []nodeParamRule{
		stringNodeParam("api_key", &apiKey, false, false),
		stringNodeParam("query", &defaults.Query, false, true),
		enumNodeParam("time_period", googleSearchTimePeriodValues, &defaults.TimePeriod),
		stringNodeParam("country", &defaults.Country, true, false),
		stringNodeParam("language", &defaults.Language, true, false),
		boundedIntNodeParam("top_n", 1, serpWizMaxResults, &defaults.TopN),
	})
	if err != nil {
		return nil, err
	}
	return newSerpWizTool(nil, apiKey, defaults), nil
}

// buildOneCLITool reads the OneCLI node's settings. The session token is
// stored as api_key, the field every Canvas tool uses for its secret, so the
// shared masking and export-clearing paths cover it.
func buildOneCLITool(params map[string]any) (einotool.BaseTool, error) {
	token, apiURL := "", ""
	if value, ok := params["api_key"]; ok && value != nil {
		var valid bool
		token, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "onecli")
		}
	}
	if value, ok := params["api_url"]; ok && value != nil {
		var valid bool
		apiURL, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_url", "onecli")
		}
		if trimmed := strings.TrimSpace(apiURL); trimmed != "" {
			parsed, err := url.Parse(trimmed)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
				return nil, fmt.Errorf("agent tool: tool %q requires api_url to be an http(s) address such as %s, or blank for OneCLI Cloud", "onecli", OneCLIDefaultAPIURL)
			}
		}
	}
	return NewOneCLITool(token, apiURL), nil
}

// buildFamulorTool reads the Famulor node's settings. The API key is stored
// as api_key, the field every Canvas tool uses for its secret, so the shared
// masking and export-clearing paths cover it. Write operations stay off
// unless allow_write_actions is turned on. id, lead_id, assistant_id,
// to_number, and search prefill the matching model arguments.
func buildFamulorTool(params map[string]any) (einotool.BaseTool, error) {
	const name = "famulor"
	text, err := nodeStringParams(params, name, "api_key", "id", "lead_id", "assistant_id", "to_number", "search")
	if err != nil {
		return nil, err
	}
	operation, ok := nodeOperationParam(params, famulorOperationNames)
	if !ok {
		return nil, fmt.Errorf("agent tool: tool %q has unsupported operation %v", name, params["operation"])
	}
	limit, err := nodeLimitParam(params, name, famulorMaxLimit)
	if err != nil {
		return nil, err
	}
	allowWrites, err := nodeBoolParam(params, name, "allow_write_actions")
	if err != nil {
		return nil, err
	}
	return newFamulorTool(nil, text["api_key"], famulorDefaults{
		Operation:         operation,
		Limit:             limit,
		AllowWriteActions: allowWrites,
		ID:                text["id"],
		LeadID:            text["lead_id"],
		AssistantID:       text["assistant_id"],
		ToNumber:          text["to_number"],
		Search:            text["search"],
	}), nil
}

func buildOctenTool(params map[string]any) (einotool.BaseTool, error) {
	return NewOctenToolWith(nil, params)
}

func parseOctenParams(params map[string]any) (string, octenDefaults, error) {
	defaults := octenDefaults{}
	apiKey := ""
	if value, ok := params["api_key"]; ok {
		var valid bool
		apiKey, valid = value.(string)
		if !valid {
			return "", defaults, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "octen")
		}
	}
	if value, ok := params["query"]; ok && value != nil {
		query, valid := value.(string)
		if !valid {
			return "", defaults, fmt.Errorf("agent tool: tool %q requires string node-level param query", "octen")
		}
		defaults.Query = query
	}
	if value, ok := params["time_range"]; ok {
		timeRange, valid := value.(string)
		normalized := strings.ToLower(strings.TrimSpace(timeRange))
		if !valid || (normalized != "" && !slices.Contains(octenTimeRanges, normalized)) {
			return "", defaults, fmt.Errorf("agent tool: tool %q requires time_range to be any, day, week, month, year, or blank for the default", "octen")
		}
		defaults.TimeRange = normalized
	}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 || topN > octenMaxResults {
			return "", defaults, fmt.Errorf("agent tool: tool %q requires integer node-level param top_n within [1, %d]", "octen", octenMaxResults)
		}
		defaults.TopN = topN
	}
	return apiKey, defaults, nil
}

func buildGainflowTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := gainflowDefaults{}
	apiKey := ""
	if value, ok := params["api_key"]; ok {
		var valid bool
		apiKey, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "gainflow")
		}
	}
	if value, ok := params["query"]; ok && value != nil {
		query, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param query", "gainflow")
		}
		defaults.Query = query
	}
	if value, ok := params["freshness"]; ok {
		freshness, valid := value.(string)
		normalized := strings.ToLower(strings.TrimSpace(freshness))
		if !valid || (normalized != "" && !slices.Contains(gainflowFreshnessValues, normalized)) {
			return nil, fmt.Errorf("agent tool: tool %q requires freshness to be any, day, week, month, year, or blank for the default", "gainflow")
		}
		defaults.Freshness = normalized
	}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 || topN > gainflowMaxResults {
			return nil, fmt.Errorf("agent tool: tool %q requires integer node-level param top_n within [1, %d]", "gainflow", gainflowMaxResults)
		}
		defaults.TopN = topN
	}
	return newGainflowTool(nil, apiKey, defaults), nil
}

func buildTinyFishSearchTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := tinyFishSearchDefaults{}
	apiKey := ""
	if value, ok := params["api_key"]; ok {
		var valid bool
		apiKey, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "tinyfish")
		}
	}
	if value, ok := params["query"]; ok && value != nil {
		query, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param query", "tinyfish")
		}
		defaults.Query = query
	}
	if value, ok := params["domain_type"]; ok {
		domainType, valid := value.(string)
		normalized := strings.ToLower(strings.TrimSpace(domainType))
		if !valid || (normalized != "" && !slices.Contains(tinyFishSearchDomainTypeValues, normalized)) {
			return nil, fmt.Errorf("agent tool: tool %q requires domain_type to be web, news, research_paper, or blank for the default", "tinyfish")
		}
		defaults.DomainType = normalized
	}
	if value, ok := params["location"]; ok {
		location, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param location", "tinyfish")
		}
		defaults.Location = strings.TrimSpace(location)
	}
	if value, ok := params["language"]; ok {
		language, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param language", "tinyfish")
		}
		defaults.Language = strings.TrimSpace(language)
	}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 || topN > tinyFishSearchMaxResults {
			return nil, fmt.Errorf("agent tool: tool %q requires integer node-level param top_n within [1, %d]", "tinyfish", tinyFishSearchMaxResults)
		}
		defaults.TopN = topN
	}
	return newTinyFishSearchTool(nil, apiKey, defaults), nil
}

func buildDatacircleTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := datacircleDefaults{}
	if value, ok := params["api"]; ok {
		api, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api", "datacircle")
		}
		defaults.API = strings.TrimSpace(api)
	}
	if value, ok := params["sort"]; ok {
		sortBy, valid := value.(string)
		if !valid || !slices.Contains(datacircleSortValues, sortBy) {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported sort %v", "datacircle", value)
		}
		defaults.Sort = sortBy
	}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 || topN > datacircleMaxResults {
			return nil, fmt.Errorf("agent tool: tool %q requires integer node-level param top_n within [1, %d]", "datacircle", datacircleMaxResults)
		}
		defaults.TopN = topN
	}
	return newDatacircleTool(nil, defaults), nil
}

func buildSearch1APITool(params map[string]any) (einotool.BaseTool, error) {
	defaults := search1APIDefaults{}
	apiKey := ""
	if value, ok := params["api_key"]; ok {
		var valid bool
		apiKey, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "search1api")
		}
	}
	if value, ok := params["channel"]; ok {
		channel, valid := value.(string)
		if !valid || (channel != search1APIChannelGeneral && channel != search1APIChannelNews) {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported channel %v", "search1api", value)
		}
		defaults.Channel = channel
	}
	if value, ok := params["search_service"]; ok {
		searchService, valid := value.(string)
		channel := defaults.Channel
		if channel == "" {
			channel = search1APIChannelGeneral
		}
		if !valid || (searchService != "" && !slices.Contains(search1APIChannelServices(channel), searchService)) {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported search_service %v for the %s channel", "search1api", value, channel)
		}
		defaults.SearchService = searchService
	}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 || topN > search1APIMaxResults {
			return nil, fmt.Errorf("agent tool: tool %q requires integer node-level param top_n within [1, %d]", "search1api", search1APIMaxResults)
		}
		defaults.TopN = topN
	}
	return newSearch1APITool(nil, apiKey, defaults), nil
}

func buildSearch1APICrawlTool(params map[string]any) (einotool.BaseTool, error) {
	apiKey := ""
	if value, ok := params["api_key"]; ok {
		var valid bool
		apiKey, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", search1APICrawlToolName)
		}
	}
	defaultURL := ""
	if value, ok := params["url"]; ok {
		var valid bool
		defaultURL, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param url", search1APICrawlToolName)
		}
	}
	return newSearch1APICrawlTool(nil, apiKey, defaultURL), nil
}

func buildSpecStreamTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := specstreamDefaults{}
	apiKey := ""
	if value, ok := params["api_key"]; ok {
		var valid bool
		apiKey, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", "specstream")
		}
	}
	if value, ok := params["passages"]; ok {
		passages, valid := value.(bool)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires boolean node-level param passages", "specstream")
		}
		defaults.Passages = passages
	}
	if value, ok := params["top_n"]; ok {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 || topN > specstreamMaxResults {
			return nil, fmt.Errorf("agent tool: tool %q requires integer node-level param top_n within [1, %d]", "specstream", specstreamMaxResults)
		}
		defaults.TopN = topN
	}
	return newSpecStreamTool(nil, apiKey, defaults), nil
}

func buildSpecStreamExtractTool(params map[string]any) (einotool.BaseTool, error) {
	apiKey := ""
	if value, ok := params["api_key"]; ok {
		var valid bool
		apiKey, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param api_key", specstreamExtractToolName)
		}
	}
	defaultURL := ""
	if value, ok := params["url"]; ok {
		var valid bool
		defaultURL, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param url", specstreamExtractToolName)
		}
	}
	return newSpecStreamExtractTool(nil, apiKey, defaultURL), nil
}

// anySearchAPIKeyParam reads the node-level api_key. AnySearch works without a
// key, so a missing, null or blank value means anonymous access.
func anySearchAPIKeyParam(params map[string]any, toolName string) (string, error) {
	value, ok := params["api_key"]
	if !ok || value == nil {
		return "", nil
	}
	apiKey, valid := value.(string)
	if !valid {
		return "", fmt.Errorf("agent tool: tool %q requires string node-level param api_key", toolName)
	}
	apiKey = strings.TrimSpace(apiKey)
	if strings.ContainsAny(apiKey, "\r\n") {
		return "", fmt.Errorf("agent tool: tool %q has an invalid api_key", toolName)
	}
	return apiKey, nil
}

func buildAnySearchTool(params map[string]any) (einotool.BaseTool, error) {
	apiKey, err := anySearchAPIKeyParam(params, anySearchToolName)
	if err != nil {
		return nil, err
	}
	defaults := anySearchDefaults{}
	if value, ok := params["top_n"]; ok && value != nil {
		topN, valid := strictInt(value)
		if !valid || topN <= 0 || topN > anySearchMaxResults {
			return nil, fmt.Errorf("agent tool: tool %q requires integer node-level param top_n within [1, %d]", anySearchToolName, anySearchMaxResults)
		}
		defaults.TopN = topN
	}
	if value, ok := params["zone"]; ok && value != nil {
		zone, valid := value.(string)
		zone = strings.ToLower(strings.TrimSpace(zone))
		if !valid || (zone != "" && !slices.Contains(anySearchZones, zone)) {
			return nil, fmt.Errorf("agent tool: tool %q has unsupported zone %v, it should be one of %v", anySearchToolName, value, anySearchZones)
		}
		defaults.Zone = zone
	}
	if value, ok := params["language"]; ok && value != nil {
		language, valid := value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param language", anySearchToolName)
		}
		defaults.Language = strings.TrimSpace(language)
	}
	return newAnySearchTool(nil, apiKey, defaults), nil
}

func buildAnySearchDiscoverTool(params map[string]any) (einotool.BaseTool, error) {
	apiKey, err := anySearchAPIKeyParam(params, anySearchDiscoverToolName)
	if err != nil {
		return nil, err
	}
	return NewAnySearchDiscoverToolWith(nil, apiKey), nil
}

func buildAnySearchExtractTool(params map[string]any) (einotool.BaseTool, error) {
	apiKey, err := anySearchAPIKeyParam(params, anySearchExtractToolName)
	if err != nil {
		return nil, err
	}
	defaultURL := ""
	if value, ok := params["url"]; ok && value != nil {
		var valid bool
		defaultURL, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param url", anySearchExtractToolName)
		}
	}
	return newAnySearchExtractTool(nil, apiKey, defaultURL), nil
}

// buildScrapeDoExtractTool reads the node settings. A missing or null setting
// keeps its default; a missing api_key is reported when the tool runs.
func buildScrapeDoExtractTool(params map[string]any) (einotool.BaseTool, error) {
	var config scrapeDoExtractConfig
	for name, target := range map[string]*string{"api_key": &config.APIKey, "url": &config.DefaultURL} {
		if value, ok := params[name]; ok && value != nil {
			text, valid := value.(string)
			if !valid {
				return nil, fmt.Errorf("agent tool: tool %q requires string node-level param %s", scrapeDoExtractToolName, name)
			}
			*target = text
		}
	}
	for name, target := range map[string]*bool{"render": &config.Render, "super": &config.Super} {
		if value, ok := params[name]; ok && value != nil {
			flag, valid := value.(bool)
			if !valid {
				return nil, fmt.Errorf("agent tool: tool %q requires boolean node-level param %s", scrapeDoExtractToolName, name)
			}
			*target = flag
		}
	}
	return newScrapeDoExtractTool(nil, config), nil
}

// buildDeepLTool and buildQWeatherTool take the node-level api_key without
// type enforcement: an unusable value is left out, so the tool falls back to
// DEEPL_API_KEY / QWEATHER_API_KEY and reports the missing credential itself.
func buildDeepLTool(params map[string]any) (einotool.BaseTool, error) {
	apiKey, _ := stringParam(params, "api_key")
	return NewDeepLToolWith(nil, apiKey), nil
}

func buildQWeatherTool(params map[string]any) (einotool.BaseTool, error) {
	apiKey, _ := stringParam(params, "api_key")
	return NewQWeatherToolWith(nil, apiKey), nil
}

func buildTushareTool(params map[string]any) (einotool.BaseTool, error) {
	var token string
	if value, exists := params["token"]; exists {
		var valid bool
		token, valid = value.(string)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param token", tushareToolName)
		}
	}
	// An empty token builds fine; InvokableRun reports it as a node
	// configuration error, so the registry can still construct every tool.
	return newTushareTool(nil, tushareParams{Token: strings.TrimSpace(token)}), nil
}

func buildWikipediaTool(params map[string]any) (einotool.BaseTool, error) {
	topN := defaultWikipediaTopN
	language := defaultWikipediaLanguage
	if v, ok := intParam(params, "top_n"); ok {
		topN = v
	}
	if topN <= 0 {
		return nil, fmt.Errorf("agent tool: tool %q requires positive integer node-level param top_n", "wikipedia")
	}
	if v, ok := stringParam(params, "language"); ok {
		language = strings.TrimSpace(v)
	}
	if language == "" {
		return nil, fmt.Errorf("agent tool: tool %q requires non-empty string node-level param language", "wikipedia")
	}
	if !WikipediaLanguageSupported(language) {
		return nil, fmt.Errorf("agent tool: tool %q unsupported node-level param language %q", "wikipedia", language)
	}
	return NewWikipediaToolWithParams(nil, topN, language), nil
}

func buildYahooFinanceTool(params map[string]any) (einotool.BaseTool, error) {
	defaults := defaultYahooFinanceParams()
	boolFields := map[string]*bool{
		"info":                &defaults.Info,
		"history":             &defaults.History,
		"count":               &defaults.Count,
		"financials":          &defaults.Financials,
		"income_stmt":         &defaults.IncomeStmt,
		"balance_sheet":       &defaults.BalanceSheet,
		"cash_flow_statement": &defaults.CashFlowStatement,
		"news":                &defaults.News,
	}
	for key, target := range boolFields {
		value, exists := params[key]
		if !exists {
			continue
		}
		flag, valid := value.(bool)
		if !valid {
			return nil, fmt.Errorf("agent tool: tool %q requires boolean node-level param %s", "yahoo_finance", key)
		}
		*target = flag
	}
	return NewYahooFinanceToolWithDefaults(nil, defaults), nil
}

func decodeExeSQLConnParams(params map[string]any) (exesqlConnParams, error) {
	if len(params) == 0 {
		return exesqlConnParams{}, fmt.Errorf(
			"agent tool: execute_sql requires node-level params " +
				"(db_type/host/port/database/username/password)",
		)
	}
	conn, err := NewExeSQLConnParams(params)
	if err != nil {
		return exesqlConnParams{}, fmt.Errorf("agent tool: execute_sql config: %w", err)
	}
	if err := conn.check(); err != nil {
		return exesqlConnParams{}, fmt.Errorf("agent tool: execute_sql config: %w", err)
	}
	return conn, nil
}

func stringParam(params map[string]any, key string) (string, bool) {
	v, ok := params[key]
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

func intParam(params map[string]any, key string) (int, bool) {
	v, ok := params[key]
	if !ok {
		return 0, false
	}
	switch x := v.(type) {
	case int:
		return x, true
	case int32:
		return int(x), true
	case int64:
		return int(x), true
	case float64:
		return int(x), true
	default:
		return 0, false
	}
}

func floatParam(params map[string]any, key string) (float64, bool) {
	v, ok := params[key]
	if !ok {
		return 0, false
	}
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	default:
		return 0, false
	}
}

func stringSliceParam(params map[string]any, key string) ([]string, bool, error) {
	v, ok := params[key]
	if !ok {
		return nil, false, nil
	}
	switch x := v.(type) {
	case []string:
		return append([]string(nil), x...), true, nil
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			s, ok := item.(string)
			if !ok {
				return nil, true, fmt.Errorf("%s must be a string list", key)
			}
			if strings.TrimSpace(s) != "" {
				out = append(out, strings.TrimSpace(s))
			}
		}
		return out, true, nil
	default:
		return nil, true, fmt.Errorf("%s must be a string list", key)
	}
}

func strictInt(value any) (int, bool) {
	switch x := value.(type) {
	case int:
		return x, true
	case int32:
		return int(x), true
	case int64:
		if int64(int(x)) != x {
			return 0, false
		}
		return int(x), true
	case float64:
		maxInt := int(^uint(0) >> 1)
		minInt := -maxInt - 1
		if math.Trunc(x) != x || x >= float64(maxInt) || x <= float64(minInt) {
			return 0, false
		}
		return int(x), true
	default:
		return 0, false
	}
}

// nodeOperationParam reads an optional operation node param, lowercased and
// trimmed. ok is false when it is not a string or not one of allowed; blank
// means the tool's default.
func nodeOperationParam(params map[string]any, allowed []string) (string, bool) {
	value, present := params["operation"]
	if !present || value == nil {
		return "", true
	}
	operation, valid := value.(string)
	normalized := strings.ToLower(strings.TrimSpace(operation))
	if !valid || (normalized != "" && !slices.Contains(allowed, normalized)) {
		return "", false
	}
	return normalized, true
}

// nodeLimitParam reads the optional top_n and limit node params (limit wins
// when both are set) within [1, max]. 0 means unset.
func nodeLimitParam(params map[string]any, toolName string, max int) (int, error) {
	limit := 0
	for _, key := range []string{"top_n", "limit"} {
		value, present := params[key]
		if !present || value == nil {
			continue
		}
		n, valid := strictInt(value)
		if !valid || n <= 0 || n > max {
			return 0, fmt.Errorf("agent tool: tool %q requires integer node-level param %s within [1, %d]", toolName, key, max)
		}
		limit = n
	}
	return limit, nil
}

// nodeStringParams reads optional string node params, trimmed. Missing and
// nil keys are left out; any other non-string value is an error.
func nodeStringParams(params map[string]any, toolName string, keys ...string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, key := range keys {
		if value, present := params[key]; !present || value == nil {
			continue
		}
		text, ok := stringParam(params, key)
		if !ok {
			return nil, fmt.Errorf("agent tool: tool %q requires string node-level param %s", toolName, key)
		}
		out[key] = strings.TrimSpace(text)
	}
	return out, nil
}

// nodeBoolParam reads an optional boolean node param.
func nodeBoolParam(params map[string]any, toolName, key string) (bool, error) {
	if value, present := params[key]; !present || value == nil {
		return false, nil
	}
	flag, ok := boolParam(params, key)
	if !ok {
		return false, fmt.Errorf("agent tool: tool %q requires boolean node-level param %s", toolName, key)
	}
	return flag, nil
}

func boolParam(params map[string]any, key string) (bool, bool) {
	v, ok := params[key]
	if !ok {
		return false, false
	}
	b, ok := v.(bool)
	return b, ok
}
