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

package handler

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/service"
)

// memoryRetrieveLimitMax is the page cap every retrieval endpoint shares. Asking
// for more is clamped rather than rejected: a caller that wants the whole memory
// gets the largest page instead of an empty result because a flag was set too
// high.
const memoryRetrieveLimitMax = 100

// Hybrid retrieval defaults shared by the query-string and body endpoints.
const (
	memorySimilarityThresholdDefault      = 0.2
	memoryKeywordsSimilarityWeightDefault = 0.7
)

// parseMemoryRetrievalWeights parses the two hybrid retrieval knobs from query
// parameters. An omitted value takes the shared default; explicit 0 and 1 are
// valid. Invalid or out-of-range values are rejected with the argument code.
func parseMemoryRetrievalWeights(c *gin.Context) (float64, float64, bool) {
	similarityThreshold, err := strconv.ParseFloat(
		c.DefaultQuery("similarity_threshold", strconv.FormatFloat(memorySimilarityThresholdDefault, 'f', -1, 64)), 64)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, "similarity_threshold must be a finite number between 0 and 1")
		return 0, 0, false
	}
	if err := checkUnitInterval("similarity_threshold", similarityThreshold); err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return 0, 0, false
	}
	keywordsWeight, err := strconv.ParseFloat(
		c.DefaultQuery("keywords_similarity_weight", strconv.FormatFloat(memoryKeywordsSimilarityWeightDefault, 'f', -1, 64)), 64)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, "keywords_similarity_weight must be a finite number between 0 and 1")
		return 0, 0, false
	}
	if err := checkUnitInterval("keywords_similarity_weight", keywordsWeight); err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return 0, 0, false
	}
	return similarityThreshold, keywordsWeight, true
}

// parseMemoryPageLimit parses a bounded page-size query parameter. A missing
// value takes defaultLimit; a non-numeric or out-of-range value is rejected
// with the same argument error for the key.
func parseMemoryPageLimit(c *gin.Context, key string, defaultLimit int) (int, bool) {
	limit, _ := strconv.Atoi(c.DefaultQuery(key, strconv.Itoa(defaultLimit)))
	if limit <= 0 || limit > memoryRetrieveLimitMax {
		common.RespondError(c, common.CodeArgumentError,
			fmt.Sprintf("%s must be between 1 and %d", key, memoryRetrieveLimitMax))
		return 0, false
	}
	return limit, true
}

// memoryRetrieveOverrides are the tuning knobs the internal endpoint accepts.
//
// They are ablations, not product parameters: arms/boosts/fusion/quotas exist
// so an offline experiment can hold one variable still, and each of them
// changes what the page contains. Keeping them on a separate path means the
// public contract is the small set of parameters a caller can reason about,
// while the experiment harness keeps the knobs it needs.
var memoryRetrieveOverrides = map[string]string{
	"arms":              "string",
	"boosts":            "string",
	"fusion":            "enum:rrf,weighted_sum",
	"topic_quota":       "int",
	"overview_quota":    "int",
	"entity_quota":      "int",
	"raw_quota":         "int",
	"observation_quota": "ratio",
	"evidence_floor":    "ratio",
	"superseded_last":   "enum:on,off",
}

// memoryExperimentKnobNames returns the override names sorted, so the public
// endpoint can name the offending one deterministically. One map feeds both the
// rejection on GET /facts and the accepted vocabulary on the internal path;
// TestMemoryExperimentKnobsMatchOverrides keeps them from drifting apart.
func memoryExperimentKnobNames() []string {
	names := make([]string, 0, len(memoryRetrieveOverrides))
	for name := range memoryRetrieveOverrides {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// memoryExperimentKnobs are the override names sorted, so the public endpoint
// can name the offending one deterministically.
var memoryExperimentKnobs = memoryExperimentKnobNames()

// memoryExperimentQueryOverride returns the first experiment knob a legacy
// request named, or "" when it named none.
func memoryExperimentQueryOverride(c *gin.Context) string {
	for _, key := range memoryExperimentKnobs {
		if strings.TrimSpace(c.Query(key)) != "" {
			return key
		}
	}
	return ""
}

// memoryRetrieveRequest is the body of POST /memories/:id/retrieve.
//
// JSON rather than query parameters because the request has structure (types is
// a list, valid_at is a window, overrides is a map); a query string with twenty
// optional keys is where the old /facts endpoint ended up.
type memoryRetrieveRequest struct {
	Query               string                      `json:"query"`
	Limit               int                         `json:"limit"`
	Offset              int                         `json:"offset"`
	Types               []string                    `json:"types"`
	AgentID             string                      `json:"agent_id"`
	SessionID           string                      `json:"session_id"`
	UserID              string                      `json:"user_id"`
	AsOf                string                      `json:"as_of"`
	ValidAtFrom         string                      `json:"valid_at_from"`
	ValidAtTo           string                      `json:"valid_at_to"`
	QueryDate           string                      `json:"query_date"`
	Profile             string                      `json:"profile"`
	SimilarityThreshold *float64                    `json:"similarity_threshold"`
	KeywordsSimilarityW *float64                    `json:"keywords_similarity_weight"`
	RawAgentChars       optionalMemoryRawAgentChars `json:"raw_agent_chars"`
	Overrides           map[string]interface{}      `json:"overrides"`
}

// GetMemoryStatus handles GET /api/v1/memories/:memory_id/status.
//
// It is the counter view a caller polls while a memory ingests: row counts per
// family, outstanding tasks, consolidation state, and the server's own
// "settled" verdict. The previous advice was to fetch the whole memory view and
// compare row-count fingerprints; that is wrong while extraction is queued and
// wrong again while consolidation is still running.
func (h *MemoryHandler) GetMemoryStatus(c *gin.Context) {
	memoryID := strings.TrimSpace(c.Param("memory_id"))
	if memoryID == "" {
		common.RespondError(c, common.CodeArgumentError, "memory_id is required")
		return
	}
	result, err := h.memoryService.GetMemoryStatus(c.Request.Context(), memoryID)
	if err != nil {
		if respondPermissionErrorIf(c, err, true) {
			return
		}
		if isMemoryServiceNotFound(err) {
			common.RespondError(c, common.CodeNotFound, err.Error())
			return
		}
		common.RespondError(c, common.CodeServerError, err.Error())
		return
	}
	common.RespondSuccess(c, result, "success")
}

// RetrieveMemoryFacts handles POST /api/v1/memories/:memory_id/retrieve.
//
// It is the same recall the /facts endpoint runs, addressed as a request body
// instead of a query string. The public path accepts the product parameters and
// rejects `overrides`; the internal path (registered under /internal) accepts
// the override map and nothing about its values is part of the API contract.
func (h *MemoryHandler) RetrieveMemoryFacts(c *gin.Context) {
	memoryID := strings.TrimSpace(c.Param("memory_id"))
	if memoryID == "" {
		common.RespondError(c, common.CodeArgumentError, "memory_id is required")
		return
	}
	internal := strings.Contains(c.FullPath(), "/internal/")
	var request memoryRetrieveRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		if errors.Is(err, errInvalidRawAgentChars) {
			common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, invalidRawAgentChars)
			return
		}
		common.RespondError(c, common.CodeArgumentError, "body is required: "+err.Error())
		return
	}
	filterDict, params, ok := memoryRetrieveParams(c, &request, internal)
	if !ok {
		return
	}
	res, code, err := h.memoryService.SearchFacts(c.Request.Context(), memoryID, filterDict, params)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccessList(c, res, "success")
}

// memoryRetrieveParams turns a retrieve request into the filter and parameter
// maps SearchFacts already understands, validating every field up front.
func memoryRetrieveParams(c *gin.Context, request *memoryRetrieveRequest, internal bool) (map[string]interface{}, map[string]interface{}, bool) {
	limit := request.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > memoryRetrieveLimitMax {
		limit = memoryRetrieveLimitMax
	}
	if request.Offset < 0 {
		common.RespondError(c, common.CodeArgumentError, "offset must be greater than or equal to 0")
		return nil, nil, false
	}
	similarityThreshold := memorySimilarityThresholdDefault
	if request.SimilarityThreshold != nil {
		similarityThreshold = *request.SimilarityThreshold
	}
	keywordsWeight := memoryKeywordsSimilarityWeightDefault
	if request.KeywordsSimilarityW != nil {
		keywordsWeight = *request.KeywordsSimilarityW
	}
	if err := checkUnitInterval("similarity_threshold", similarityThreshold); err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return nil, nil, false
	}
	if err := checkUnitInterval("keywords_similarity_weight", keywordsWeight); err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return nil, nil, false
	}
	filterDict := map[string]interface{}{}
	if len(request.Types) > 0 {
		for _, item := range request.Types {
			if !service.IsValidMemoryMessageType(item) {
				common.RespondError(c, common.CodeArgumentError, fmt.Sprintf("message_type '%s' is not supported", item))
				return nil, nil, false
			}
		}
		filterDict["message_type"] = request.Types
	}
	// The body is the POST form of the same filters /facts takes; dropping
	// them silently would make a POST request answer a different question than
	// the same parameters on GET.
	for key, value := range map[string]string{
		"agent_id":   request.AgentID,
		"session_id": request.SessionID,
		"user_id":    request.UserID,
	} {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			filterDict[key] = trimmed
		}
	}
	params := map[string]interface{}{
		"query":                      request.Query,
		"similarity_threshold":       similarityThreshold,
		"keywords_similarity_weight": keywordsWeight,
		"top_n":                      limit,
		"offset":                     request.Offset,
	}
	if request.RawAgentChars.value != nil {
		params["raw_agent_chars"] = *request.RawAgentChars.value
	}
	// Only the default profile exists today. Accepting a name that selects
	// nothing is worse than rejecting it: the caller would believe a preset
	// was applied.
	if profile := strings.TrimSpace(request.Profile); profile != "" && profile != "default" {
		common.RespondError(c, common.CodeArgumentError, "unknown profile: "+profile)
		return nil, nil, false
	}
	for key, value := range map[string]string{
		"as_of":         request.AsOf,
		"valid_at_from": request.ValidAtFrom,
		"valid_at_to":   request.ValidAtTo,
		"query_date":    request.QueryDate,
		"profile":       request.Profile,
	} {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			params[key] = trimmed
		}
	}
	if len(request.Overrides) > 0 {
		if !internal {
			common.RespondError(c, common.CodeArgumentError, "overrides are only accepted on the internal retrieve endpoint")
			return nil, nil, false
		}
		if !applyMemoryRetrieveOverrides(c, params, request.Overrides) {
			return nil, nil, false
		}
		if err := service.ValidateMemoryQuotaOverrides(request.Types, params); err != nil {
			common.RespondError(c, common.CodeArgumentError, err.Error())
			return nil, nil, false
		}
	}
	if c.Request != nil {
		if traceID := strings.TrimSpace(c.GetHeader(memoryFactTraceHeader)); traceID != "" {
			params["fact_trace_id"] = traceID
		}
	}
	return filterDict, params, true
}

// applyMemoryRetrieveOverrides validates and copies the ablation knobs. Unknown
// keys are rejected: a typo in an experiment flag must not quietly mean "use the
// default", which is how a knob ends up measured as "no effect".
func applyMemoryRetrieveOverrides(c *gin.Context, params map[string]interface{}, overrides map[string]interface{}) bool {
	for key, raw := range overrides {
		kind, known := memoryRetrieveOverrides[key]
		if !known {
			common.RespondError(c, common.CodeArgumentError, "unknown override: "+key)
			return false
		}
		if raw == nil {
			continue
		}
		switch {
		case kind == "string":
			params[key] = strings.TrimSpace(memoryOverrideString(raw))
		case strings.HasPrefix(kind, "enum:"):
			value := strings.ToLower(strings.TrimSpace(memoryOverrideString(raw)))
			allowed := strings.Split(strings.TrimPrefix(kind, "enum:"), ",")
			valid := false
			for _, option := range allowed {
				if value == option {
					valid = true
					break
				}
			}
			if !valid {
				common.RespondError(c, common.CodeArgumentError, key+" must be one of "+strings.Join(allowed, ", "))
				return false
			}
			params[key] = value
		case kind == "int":
			value, err := strconv.Atoi(strings.TrimSpace(memoryOverrideString(raw)))
			if err != nil || value < 0 {
				common.RespondError(c, common.CodeArgumentError, key+" must be a non-negative integer")
				return false
			}
			params[key] = value
		case kind == "ratio":
			value, err := strconv.ParseFloat(strings.TrimSpace(memoryOverrideString(raw)), 64)
			if err != nil {
				common.RespondError(c, common.CodeArgumentError, key+" must be a number between 0 and 1")
				return false
			}
			if err := checkUnitInterval(key, value); err != nil {
				common.RespondError(c, common.CodeArgumentError, err.Error())
				return false
			}
			params[key] = value
		}
	}
	return true
}

func memoryOverrideString(raw interface{}) string {
	switch value := raw.(type) {
	case string:
		return value
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	default:
		return ""
	}
}

func checkUnitInterval(name string, value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1 {
		return fmt.Errorf("%s must be a finite number between 0 and 1", name)
	}
	return nil
}
