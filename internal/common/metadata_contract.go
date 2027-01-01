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

package common

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// The precisions a time field can declare. The precision fixes the one shape the
// field stores, so two values of the field always compare as text in time order:
//
//	year      2006
//	month     2006-01
//	day       2006-01-02
//	datetime  2006-01-02T15:04:05
const (
	MetadataPrecisionYear     = "year"
	MetadataPrecisionMonth    = "month"
	MetadataPrecisionDay      = "day"
	MetadataPrecisionDatetime = "datetime"
)

// metadataPrecisionFormats lists the precisions from coarse to fine. The position
// is the rank: a value can be cut to an earlier precision, never extended to a
// later one.
var metadataPrecisionFormats = []struct {
	precision string
	layout    string
	hint      string
}{
	{MetadataPrecisionYear, "2006", "YYYY"},
	{MetadataPrecisionMonth, "2006-01", "YYYY-MM"},
	{MetadataPrecisionDay, "2006-01-02", "YYYY-MM-DD"},
	{MetadataPrecisionDatetime, "2006-01-02T15:04:05", "YYYY-MM-DDTHH:MM:SS"},
}

func metadataPrecisionRank(precision string) int {
	for rank, format := range metadataPrecisionFormats {
		if format.precision == precision {
			return rank
		}
	}
	return -1
}

// NormalizeMetadataTimePrecision returns the canonical spelling of a declared
// precision. Blank is valid and means the field declares none.
func NormalizeMetadataTimePrecision(precision string) (string, bool) {
	precision = strings.ToLower(strings.TrimSpace(precision))
	return precision, precision == "" || metadataPrecisionRank(precision) >= 0
}

// Why a value does not meet its field's contract.
var (
	ErrMetadataContractType      = errors.New("value does not fit the field type")
	ErrMetadataContractPrecision = errors.New("value does not have the field's time precision")
	ErrMetadataContractEnum      = errors.New("value is not one of the field's defined values")
)

// MetadataFieldContract is what every value of one metadata field is held to.
type MetadataFieldContract struct {
	// Type is one of MetadataTypeString/Number/Time/List.
	Type string
	// TimePrecision applies to a time field. Blank means the field declares none:
	// its dates and timestamps are accepted as they are, so its values do not
	// share one shape and the field cannot take a range.
	TimePrecision string
	// Enum is the closed set of values, in the shape the store holds them. Empty
	// means the field is open.
	Enum []string
}

// NewMetadataFieldContract returns the contract of one declared field. ok is
// false for a field without a supported type, which declares nothing to enforce.
func NewMetadataFieldContract(def MetadataFieldDef) (MetadataFieldContract, bool) {
	contract := MetadataFieldContract{Type: strings.ToLower(strings.TrimSpace(def.Type))}
	if !IsMetadataValueType(contract.Type) {
		return MetadataFieldContract{}, false
	}
	if contract.Type == MetadataTypeTime {
		if precision, ok := NormalizeMetadataTimePrecision(def.TimePrecision); ok {
			contract.TimePrecision = precision
		}
	}
	contract.Enum = contract.normalizeEnum(def.Enum)
	return contract, true
}

// DeclaredMetadataContracts maps every field the dataset declares to its
// contract. It covers the same fields as DeclaredMetadataTypes.
func DeclaredMetadataContracts(parserConfig map[string]any) map[string]MetadataFieldContract {
	out := map[string]MetadataFieldContract{}
	for _, def := range DeclaredMetadataFieldsFromParserConfig(parserConfig) {
		if contract, ok := NewMetadataFieldContract(def); ok {
			out[def.Key] = contract
		}
	}
	return out
}

// normalizeEnum trims and de-duplicates the declared values and brings them to
// the shape a stored value has, so that a declaration and a value always compare
// equal when they mean the same thing. The store splits the items of a list on
// its delimiters, so the values of a list field are split the same way.
func (c MetadataFieldContract) normalizeEnum(declared []string) []string {
	var out []string
	seen := make(map[string]struct{}, len(declared))
	for _, raw := range declared {
		parts := []string{raw}
		if c.Type == MetadataTypeList {
			parts = splitCombinedStringList(parts)
		}
		for _, part := range parts {
			if part = strings.TrimSpace(part); part == "" {
				continue
			}
			if c.Type == MetadataTypeNumber || c.Type == MetadataTypeTime {
				if value, err := c.coerceType(part); err == nil {
					part = metadataScalarString(value)
				}
			}
			if _, ok := seen[part]; ok {
				continue
			}
			seen[part] = struct{}{}
			out = append(out, part)
		}
	}
	return out
}

// Fingerprint identifies the contract. A stored-value check records the
// fingerprint it checked against, so a later change of the declaration makes the
// record stale without a second write.
func (c MetadataFieldContract) Fingerprint() string {
	enum := slices.Clone(c.Enum)
	slices.Sort(enum)
	encoded, _ := json.Marshal([]any{c.Type, c.TimePrecision, enum})
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}

// SupportsRange reports whether values that meet the contract can be compared by
// order: numbers, and times that share one precision.
func (c MetadataFieldContract) SupportsRange() bool {
	return c.Type == MetadataTypeNumber || (c.Type == MetadataTypeTime && c.TimePrecision != "")
}

// Coerce brings a value to the contract, or says why it cannot. It never picks
// between values: a list with one item outside the enum is refused as a whole.
// It is the rule for a caller that can correct its request.
func (c MetadataFieldContract) Coerce(value any) (any, error) {
	coerced, err := c.coerceType(value)
	if err != nil || len(c.Enum) == 0 {
		return coerced, err
	}
	if c.Type == MetadataTypeList {
		kept, dropped := c.enumMembers(coerced)
		if dropped || len(kept) == 0 {
			return nil, ErrMetadataContractEnum
		}
		return kept, nil
	}
	return c.enumScalar(coerced)
}

// Collapse is Coerce for a writer that cannot correct its value: extraction and
// synced sources. It keeps the part of the value the contract can hold - the
// valid items of a list, or the first valid item for a scalar field - and fails
// only when nothing is left.
func (c MetadataFieldContract) Collapse(value any) (any, error) {
	list, isList := metadataValueList(value)
	if c.Type == MetadataTypeList {
		coerced, err := c.coerceType(value)
		if err != nil || len(c.Enum) == 0 {
			return coerced, err
		}
		kept, _ := c.enumMembers(coerced)
		if len(kept) == 0 {
			return nil, ErrMetadataContractEnum
		}
		return kept, nil
	}
	if !isList {
		return c.Coerce(value)
	}
	if c.Type == MetadataTypeString && len(c.Enum) == 0 {
		if joined, ok := CollapseMetadataListToScalar(value, c.Type); ok {
			return joined, nil
		}
		return nil, ErrMetadataContractType
	}
	err := ErrMetadataContractType
	for _, item := range list {
		coerced, itemErr := c.Coerce(item)
		if itemErr == nil {
			return coerced, nil
		}
		err = itemErr
	}
	return nil, err
}

// Holds reports whether a stored value already meets the contract as it is. A
// value that only a coercion would fix does not: a filter reads what is stored.
func (c MetadataFieldContract) Holds(value any) bool {
	if c.Type == MetadataTypeList {
		list, ok := metadataValueList(value)
		if !ok || len(list) == 0 {
			return false
		}
		for _, item := range list {
			scalar, ok := metadataScalar(item)
			if !ok || !isRenderableMetadataScalar(scalar) || !c.enumHolds(scalar) {
				return false
			}
		}
		return true
	}
	scalar, ok := metadataScalar(value)
	if !ok || !isRenderableMetadataScalar(scalar) || !c.enumHolds(scalar) {
		return false
	}
	switch c.Type {
	case MetadataTypeNumber:
		return MetadataValueType(scalar) == MetadataTypeNumber
	case MetadataTypeTime:
		text, ok := scalar.(string)
		if !ok {
			return false
		}
		normalized, err := c.normalizeTime(text)
		return err == nil && normalized == text
	default:
		return InferMetadataValueType(scalar) == MetadataTypeString
	}
}

func (c MetadataFieldContract) coerceType(value any) (any, error) {
	if c.Type != MetadataTypeTime || c.TimePrecision == "" {
		coerced, ok := CoerceMetadataValue(value, c.Type)
		if !ok {
			return nil, ErrMetadataContractType
		}
		return coerced, nil
	}
	scalar, ok := metadataScalar(value)
	if !ok {
		return nil, ErrMetadataContractType
	}
	text, isText := scalar.(string)
	if !isText {
		// 2024 is how a JSON client or a model writes a year. No other precision
		// has a numeric spelling.
		if c.TimePrecision != MetadataPrecisionYear || MetadataValueType(scalar) != MetadataTypeNumber {
			return nil, ErrMetadataContractType
		}
		text = metadataScalarString(scalar)
	}
	return c.normalizeTimeValue(text)
}

func (c MetadataFieldContract) normalizeTimeValue(text string) (any, error) {
	normalized, err := c.normalizeTime(text)
	if err != nil {
		return nil, err
	}
	return normalized, nil
}

// normalizeTime rewrites a time to the field's precision. A finer value is cut:
// the declaration says the rest carries no meaning for the field. A coarser one
// is refused, because the missing part would have to be invented. A zone is
// converted to UTC first, as NormalizeMetadataTimeValue does.
func (c MetadataFieldContract) normalizeTime(text string) (string, error) {
	if c.TimePrecision == "" {
		normalized, ok := NormalizeMetadataTimeValue(text)
		if !ok {
			return "", ErrMetadataContractType
		}
		return normalized, nil
	}
	parsed, precision, ok := parseMetadataTime(text)
	if !ok {
		return "", ErrMetadataContractType
	}
	rank := metadataPrecisionRank(c.TimePrecision)
	if rank < 0 || metadataPrecisionRank(precision) < rank {
		return "", ErrMetadataContractPrecision
	}
	return parsed.Format(metadataPrecisionFormats[rank].layout), nil
}

// parseMetadataTime reads a time and the precision it is written in.
func parseMetadataTime(text string) (time.Time, string, bool) {
	text = strings.TrimSpace(text)
	for _, partial := range []struct{ layout, precision string }{
		{"2006", MetadataPrecisionYear},
		{"2006-01", MetadataPrecisionMonth},
		{"2006/01", MetadataPrecisionMonth},
	} {
		if parsed, err := time.Parse(partial.layout, text); err == nil {
			return parsed, partial.precision, true
		}
	}
	normalized, ok := NormalizeMetadataTimeValue(text)
	if !ok {
		return time.Time{}, "", false
	}
	for _, precision := range []string{MetadataPrecisionDay, MetadataPrecisionDatetime} {
		layout := metadataPrecisionFormats[metadataPrecisionRank(precision)].layout
		if parsed, err := time.Parse(layout, normalized); err == nil {
			return parsed, precision, true
		}
	}
	return time.Time{}, "", false
}

// enumSpelling returns the declared spelling of a value. An exact match wins; a
// value that differs only in case is rewritten to the declaration.
func (c MetadataFieldContract) enumSpelling(text string) (string, bool) {
	text = strings.TrimSpace(text)
	if slices.Contains(c.Enum, text) {
		return text, true
	}
	for _, declared := range c.Enum {
		if strings.EqualFold(declared, text) {
			return declared, true
		}
	}
	return "", false
}

func (c MetadataFieldContract) enumScalar(value any) (any, error) {
	declared, ok := c.enumSpelling(metadataScalarString(value))
	if !ok {
		return nil, ErrMetadataContractEnum
	}
	if _, isText := value.(string); isText {
		return declared, nil
	}
	return value, nil
}

// enumMembers returns the items of a list that are in the enum, de-duplicated,
// and whether any item was not. The items are split first, as the store does.
func (c MetadataFieldContract) enumMembers(value any) (kept []any, dropped bool) {
	list, _ := metadataValueList(value)
	seen := make(map[string]struct{}, len(list))
	for _, item := range list {
		for _, part := range splitCombinedStringList([]string{metadataScalarString(item)}) {
			declared, ok := c.enumSpelling(part)
			if !ok {
				dropped = true
				continue
			}
			if _, ok := seen[declared]; ok {
				continue
			}
			seen[declared] = struct{}{}
			kept = append(kept, declared)
		}
	}
	return kept, dropped
}

func (c MetadataFieldContract) enumHolds(scalar any) bool {
	return len(c.Enum) == 0 || slices.Contains(c.Enum, metadataScalarString(scalar))
}
