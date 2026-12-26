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

package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"ragflow/internal/common"
	modelModule "ragflow/internal/entity/models"
)

// metaFilterFieldSchema is what the schema-only prompt says about one field.
type metaFilterFieldSchema struct {
	Type        string   `json:"type,omitempty"`
	Description string   `json:"description,omitempty"`
	Enum        []string `json:"enum,omitempty"`
}

// declaredMetaFilterSchema folds the fields the datasets declare into one entry
// per key. A list type absorbs a scalar one, as it does when the conditions are
// validated, and the first non-empty description wins.
//
// The enum is the union of the declared ones, but only while every declaration
// of the key has one: a dataset that declares the key without an enum accepts
// any value, so the union would wrongly present itself as complete. Values keep
// their declared spelling, whitespace included, because "=" and "≠" do not trim.
func declaredMetaFilterSchema(fields []common.MetadataFieldDef) map[string]metaFilterFieldSchema {
	types := make(map[string]string, len(fields))
	enums := make(map[string][]string)
	open := make(map[string]bool)
	for _, field := range fields {
		if fieldType := strings.ToLower(strings.TrimSpace(field.Type)); fieldType != "" {
			mergeDeclaredMetadataType(types, field.Key, fieldType)
		}
		hasValue := false
		for _, value := range field.Enum {
			if strings.TrimSpace(value) == "" {
				continue
			}
			hasValue = true
			if !slices.Contains(enums[field.Key], value) {
				enums[field.Key] = append(enums[field.Key], value)
			}
		}
		if !hasValue {
			open[field.Key] = true
		}
	}

	descriptions := metaKeyDescriptions(fields)
	schema := make(map[string]metaFilterFieldSchema, len(fields))
	for _, field := range fields {
		entry := metaFilterFieldSchema{
			Type:        types[field.Key],
			Description: capMetaFilterDescription(descriptions[field.Key]),
		}
		if !open[field.Key] {
			entry.Enum = enums[field.Key]
		}
		schema[field.Key] = entry
	}
	return schema
}

// genMetaFilterFromSchema generates filter conditions from the declared schema
// alone, so the prompt grows with the number of fields and not with the
// documents. constraints optionally maps a key to the operator it must use.
func genMetaFilterFromSchema(ctx context.Context, chatRef *ChatModelRef, schema map[string]metaFilterFieldSchema, question string, constraints map[string]string) (*MetaFilterResult, error) {
	schemaJSON, err := marshalMetaFilterPromptJSON(schema)
	if err != nil {
		return nil, fmt.Errorf("failed to encode metadata schema: %w", err)
	}
	constraintsJSON := ""
	if len(constraints) > 0 {
		if constraintsJSON, err = marshalMetaFilterPromptJSON(constraints); err != nil {
			return nil, fmt.Errorf("failed to encode operator constraints: %w", err)
		}
	}
	systemPrompt, err := renderMetaFilterTemplate("meta_filter_schema_only", time.Now().Format("2006-01-02"), schemaJSON, question, constraintsJSON, "")
	if err != nil {
		return nil, err
	}

	var filters *MetaFilterResult
	err = chatRef.Invoke(ctx, func(ctx context.Context, chatModel *modelModule.ChatModel) error {
		result, gerr := requestMetaFilter(ctx, chatModel, systemPrompt)
		filters = result
		return gerr
	})
	if err != nil {
		return nil, err
	}

	// A key outside the schema was never offered. Evaluating it could only match
	// nothing or, for a negative operator on a key of unknown type, force the
	// full store read this mode avoids.
	for _, condition := range filters.Conditions {
		if _, ok := schema[condition.Key]; !ok {
			return nil, fmt.Errorf("generated condition uses undeclared metadata key %q", condition.Key)
		}
	}
	return filters, nil
}
