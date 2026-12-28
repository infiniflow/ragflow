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
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	memorypkg "ragflow/internal/memory"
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

// memoryRetrieveRequest binds the JSON body of POST /memories/:memory_id/retrieve.
type memoryRetrieveRequest struct {
	Query               string                      `json:"query"`
	Limit               int                         `json:"limit"`
	Offset              int                         `json:"offset"`
	Types               []string                    `json:"types"`
	AgentID             string                      `json:"agent_id"`
	SessionID           string                      `json:"session_id"`
	UserID              string                      `json:"user_id"`
	Host                string                      `json:"host"`
	AsOf                string                      `json:"as_of"`
	ValidAtFrom         string                      `json:"valid_at_from"`
	ValidAtTo           string                      `json:"valid_at_to"`
	QueryDate           string                      `json:"query_date"`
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
func (h *MemoryHandler) RetrieveMemoryFacts(c *gin.Context) {
	memoryID := strings.TrimSpace(c.Param("memory_id"))
	if memoryID == "" {
		common.RespondError(c, common.CodeArgumentError, "memory_id is required")
		return
	}
	var request memoryRetrieveRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		if errors.Is(err, errInvalidRawAgentChars) {
			common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, invalidRawAgentChars)
			return
		}
		common.RespondError(c, common.CodeArgumentError, "body is required: "+err.Error())
		return
	}
	req, ok := memoryRetrieveParams(c, &request)
	if !ok {
		return
	}
	res, code, err := h.memoryService.Retrieve(c.Request.Context(), memoryID, req)
	if err != nil {
		common.RespondError(c, code, err.Error())
		return
	}
	common.RespondSuccessList(c, res, "success")
}

func memoryRetrieveParams(c *gin.Context, request *memoryRetrieveRequest) (service.MemoryRetrieveRequest, bool) {
	var req service.MemoryRetrieveRequest
	limit := request.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > memoryRetrieveLimitMax {
		limit = memoryRetrieveLimitMax
	}
	if request.Offset < 0 {
		common.RespondError(c, common.CodeArgumentError, "offset must be greater than or equal to 0")
		return req, false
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
		return req, false
	}
	if err := checkUnitInterval("keywords_similarity_weight", keywordsWeight); err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return req, false
	}
	for _, item := range request.Types {
		if !service.IsValidMemoryMessageType(item) {
			common.RespondError(c, common.CodeArgumentError, fmt.Sprintf("message_type '%s' is not supported", item))
			return req, false
		}
	}
	host := strings.TrimSpace(request.Host)
	if host != "" {
		canonical, hostErr := memorypkg.NormalizeHost(host)
		if hostErr != nil {
			common.RespondError(c, common.CodeArgumentError, hostErr.Message)
			return req, false
		}
		host = canonical
	}
	req = service.MemoryRetrieveRequest{
		Query: request.Query, Limit: limit, Offset: request.Offset, Types: request.Types,
		AgentID: request.AgentID, SessionID: request.SessionID, UserID: request.UserID,
		Host: host,
		AsOf: strings.TrimSpace(request.AsOf), ValidAtFrom: strings.TrimSpace(request.ValidAtFrom),
		ValidAtTo: strings.TrimSpace(request.ValidAtTo), QueryDate: strings.TrimSpace(request.QueryDate),
		SimilarityThreshold: &similarityThreshold, KeywordsSimilarityWeight: &keywordsWeight,
		RawAgentChars: request.RawAgentChars.value,
	}
	if c.Request != nil {
		req.FactTraceID = strings.TrimSpace(c.GetHeader(memoryFactTraceHeader))
	}
	if len(request.Overrides) > 0 {
		if err := parseMemoryOverrides(&req.Overrides, request.Overrides); err != nil {
			common.RespondError(c, common.CodeArgumentError, err.Error())
			return req, false
		}
	}
	return req, true
}

// The experiment object is strict even though unknown top-level fields are ignored.
func parseMemoryOverrides(o *service.MemoryRetrieveOverrides, overrides map[string]any) error {
	targets := map[string]any{
		"arms":              &o.Arms,
		"boosts":            &o.Boosts,
		"fusion":            &o.Fusion,
		"topic_quota":       &o.TopicQuota,
		"overview_quota":    &o.OverviewQuota,
		"entity_quota":      &o.EntityQuota,
		"raw_quota":         &o.RawQuota,
		"observation_quota": &o.ObservationQuota,
		"evidence_floor":    &o.EvidenceFloor,
		"superseded_last":   &o.SupersededLast,
	}
	for key, raw := range overrides {
		target, ok := targets[key]
		if !ok {
			return fmt.Errorf("unknown override: %s", key)
		}
		if raw == nil {
			continue
		}
		value := strings.TrimSpace(memoryOverrideString(raw))
		switch dst := target.(type) {
		case **string:
			if key == "fusion" || key == "superseded_last" {
				value = strings.ToLower(value)
				choices := []string{"rrf", "weighted_sum"}
				if key == "superseded_last" {
					choices = []string{"on", "off"}
				}
				if value != choices[0] && value != choices[1] {
					return fmt.Errorf("%s must be one of %s", key, strings.Join(choices, ", "))
				}
			}
			*dst = &value
		case **int:
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 {
				return fmt.Errorf("%s must be a non-negative integer", key)
			}
			*dst = &n
		case **float64:
			n, err := strconv.ParseFloat(value, 64)
			if err != nil {
				return fmt.Errorf("%s must be a number between 0 and 1", key)
			}
			if err := checkUnitInterval(key, n); err != nil {
				return err
			}
			*dst = &n
		}
	}
	return nil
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
