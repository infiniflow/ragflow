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

const memorySearchLimitMax = 100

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
	if limit <= 0 || limit > memorySearchLimitMax {
		common.RespondError(c, common.CodeArgumentError,
			fmt.Sprintf("%s must be between 1 and %d", key, memorySearchLimitMax))
		return 0, false
	}
	return limit, true
}

func parseMemoryOffset(c *gin.Context) (int, bool) {
	raw, exists := c.GetQuery("offset")
	if !exists {
		return 0, true
	}
	offset, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || offset < 0 {
		common.RespondError(c, common.CodeArgumentError, "offset must be greater than or equal to 0")
		return 0, false
	}
	return offset, true
}

func parseMemoryRawAgentCharsQuery(c *gin.Context) (*int, error) {
	raw, exists := c.GetQuery("raw_agent_chars")
	if !exists {
		return nil, nil
	}
	value := strings.TrimSpace(raw)
	if value == "" {
		return nil, errInvalidRawAgentChars
	}
	limit, err := strconv.Atoi(value)
	if err != nil || limit < 0 {
		return nil, errInvalidRawAgentChars
	}
	return &limit, nil
}

// parseMemoryOverrideQuery collects bracketed overrides[<name>] query values.
// The field names stay strict; validation of keys and values happens in
// parseMemoryOverrides so HTTP and service contexts share one rule set.
func parseMemoryOverrideQuery(c *gin.Context) (map[string]any, error) {
	overrides := make(map[string]any)
	if c.Request == nil || c.Request.URL == nil {
		return overrides, nil
	}
	values := c.Request.URL.Query()
	keys := make([]string, 0)
	for key := range values {
		if key == "overrides" || strings.HasPrefix(key, "overrides[") {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		if key == "overrides" || !strings.HasSuffix(key, "]") {
			return nil, fmt.Errorf("unknown override: %s", key)
		}
		name := key[len("overrides[") : len(key)-1]
		if name == "" || strings.ContainsAny(name, "[]") {
			return nil, fmt.Errorf("unknown override: %s", name)
		}
		items := values[key]
		if len(items) == 0 {
			continue
		}
		overrides[name] = items[0]
	}
	return overrides, nil
}

func parseMemorySearchRequest(c *gin.Context) (service.MemorySearchRequest, bool) {
	var req service.MemorySearchRequest
	memoryIDs := splitQueryValues(c, "memory_id")
	query := c.Query("query")
	similarityThreshold, keywordsSimilarityWeight, ok := parseMemoryRetrievalWeights(c)
	if !ok {
		return req, false
	}
	topN, ok := parseMemoryPageLimit(c, "top_n", 20)
	if !ok {
		return req, false
	}
	offset, ok := parseMemoryOffset(c)
	if !ok {
		return req, false
	}
	rawAgentChars, err := parseMemoryRawAgentCharsQuery(c)
	if err != nil {
		common.Respond(c, http.StatusBadRequest, common.CodeArgumentError, nil, invalidRawAgentChars)
		return req, false
	}
	messageTypes := splitQueryValues(c, "message_type")
	for _, item := range messageTypes {
		if !service.IsValidMemoryMessageType(item) {
			common.RespondError(c, common.CodeArgumentError, fmt.Sprintf("message_type '%s' is not supported", item))
			return req, false
		}
	}
	overrideValues, err := parseMemoryOverrideQuery(c)
	if err != nil {
		common.RespondError(c, common.CodeArgumentError, err.Error())
		return req, false
	}
	req = service.MemorySearchRequest{
		MemoryIDs: memoryIDs, Query: query, Limit: topN, Offset: offset, Types: messageTypes,
		AgentID: c.DefaultQuery("agent_id", ""), SessionID: c.DefaultQuery("session_id", ""), UserID: c.DefaultQuery("user_id", ""),
		AsOf: strings.TrimSpace(c.Query("as_of")), ValidAtFrom: strings.TrimSpace(c.Query("valid_at_from")),
		ValidAtTo: strings.TrimSpace(c.Query("valid_at_to")), QueryDate: strings.TrimSpace(c.Query("query_date")),
		SimilarityThreshold: &similarityThreshold, KeywordsSimilarityWeight: &keywordsSimilarityWeight,
		RawAgentChars: rawAgentChars,
	}
	if len(overrideValues) > 0 {
		if err := parseMemoryOverrides(&req.Overrides, overrideValues); err != nil {
			common.RespondError(c, common.CodeArgumentError, err.Error())
			return req, false
		}
	}
	if c.Request != nil {
		req.FactTraceID = strings.TrimSpace(c.GetHeader(memoryFactTraceHeader))
	}
	return req, true
}

// GetMemoryStatus handles GET /api/v1/memories/:memory_id/status.
//
// Without task_id it is the counter view a caller polls while a memory ingests:
// row counts per family, outstanding tasks, consolidation state, and the
// server's own "settled" verdict. With task_id it reports that raw write task
// and its extraction child instead.
func (h *MemoryHandler) GetMemoryStatus(c *gin.Context) {
	memoryID := strings.TrimSpace(c.Param("memory_id"))
	if memoryID == "" {
		common.RespondError(c, common.CodeArgumentError, "memory_id is required")
		return
	}
	if rawTaskID, ok := c.GetQuery("task_id"); ok {
		result, err := h.memoryService.GetMemoryTaskStatus(c.Request.Context(), memoryID, rawTaskID)
		if err != nil {
			if respondPermissionErrorIf(c, err, true) {
				return
			}
			var notFoundErr *service.ResourceNotFoundError
			if errors.As(err, &notFoundErr) {
				common.Respond(c, http.StatusNotFound, common.CodeNotFound, nil, "Memory task not found.")
				return
			}
			common.Respond(c, http.StatusInternalServerError, common.CodeServerError, nil, "Failed to query memory task status.")
			return
		}
		common.RespondSuccess(c, result, "success")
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

// The experiment object is strict even though unknown top-level fields are ignored.
func parseMemoryOverrides(o *service.MemorySearchOverrides, overrides map[string]any) error {
	targets := map[string]any{
		"arms":              &o.Arms,
		"boosts":            &o.Boosts,
		"fusion":            &o.Fusion,
		"topic_quota":       &o.TopicQuota,
		"overview_quota":    &o.OverviewQuota,
		"entity_quota":      &o.EntityQuota,
		"transcript_quota":  &o.TranscriptQuota,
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
