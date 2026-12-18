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
	"encoding/base64"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/cespare/xxhash/v2"
)

// PtrString formats a pointer value as a string for debug/log output.
// Returns "<nil>" for nil pointers.
func PtrString[T any](p *T) string {
	if p == nil {
		return "<nil>"
	}
	return fmt.Sprintf("%v", *p)
}

// IsCompositeModelName checks if a model name is a valid composite model name format model_name@instance_name@provider_name.
func IsCompositeModelName(modelName string) bool {
	parts := strings.Split(modelName, "@")
	if len(parts) != 3 {
		return false
	}
	return !slices.Contains(parts, "")
}

var emailRe = regexp.MustCompile(`^[\w\._-]+@([\w_-]+\.)+[\w-]{2,}$`)

// IsValidEmail reports whether s matches the shared email address shape used
// by admin and service paths.
func IsValidEmail(s string) bool {
	return emailRe.MatchString(s)
}

var uuidCharsRe = regexp.MustCompile(`^[a-z0-9]+$`)

func IsUUID(uuid string) bool {
	// only lower case letters and numbers, length is 32
	if len(uuid) != 32 {
		return false
	}
	if uuidCharsRe.MatchString(uuid) {
		return true
	}
	return false
}

// BaseModelName returns the bare model name of a (possibly composite) model
// reference by stripping the trailing "@instance@provider" (or "@provider")
// segments. The split is right-anchored (rsplit("@", 2)[0] semantics) so
// model names that legitimately contain '@' (e.g. LM Studio quant suffixes)
// are preserved.
func BaseModelName(modelName string) string {
	if idx := strings.LastIndex(modelName, "@"); idx > 0 {
		base := modelName[:idx]
		if idx2 := strings.LastIndex(base, "@"); idx2 > 0 {
			return base[:idx2]
		}
		return base
	}
	return modelName
}

// ExtractCompositeName splits a composite model name into three parts.
// Returns (modelName, instanceName, providerName, true) on success,
// or ("", "", "", false) if the name is not a valid composite name.
func ExtractCompositeName(modelName string) (string, string, string, error) {
	parts := strings.Split(modelName, "@")
	if len(parts) != 3 {
		return "", "", "", fmt.Errorf("invalid model name format")
	}
	if slices.Contains(parts, "") {
		return "", "", "", fmt.Errorf("invalid model name format")
	}
	return parts[0], parts[1], parts[2], nil
}

func EncodeToBase64(email string) string {
	return base64.StdEncoding.EncodeToString([]byte(email))
}

func DecodeFromBase64(encoded string) (string, error) {
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	return string(decoded), nil
}

func FormatBytes(bytes int64) string {
	const (
		KB = 1024
		MB = KB * 1024
		GB = MB * 1024
		TB = GB * 1024
	)
	switch {
	case bytes >= TB:
		return fmt.Sprintf("%.1f TB", float64(bytes)/float64(TB))
	case bytes >= GB:
		return fmt.Sprintf("%.1f GB", float64(bytes)/float64(GB))
	case bytes >= MB:
		return fmt.Sprintf("%.1f MB", float64(bytes)/float64(MB))
	case bytes >= KB:
		return fmt.Sprintf("%.1f KB", float64(bytes)/float64(KB))
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

// FormatMinimumShouldMatchPercent converts a fractional minimum_should_match
// value to a percentage string using half-up rounding, mirroring Python's
// common.float_utils.format_minimum_should_match_percent.
func FormatMinimumShouldMatchPercent(fraction float64) string {
	// Add a tiny epsilon so values whose true product ends in .5 but are
	// represented slightly below it (e.g. 0.285*100 == 28.499...) still
	// round half-up instead of being truncated.
	return fmt.Sprintf("%d%%", int(math.Floor(fraction*100+0.5+1e-9)))
}

func FormatNumber(n int64) string {
	s := fmt.Sprintf("%d", n)
	parts := []string{}
	for i := len(s); i > 0; i -= 3 {
		start := max(i-3, 0)
		parts = append([]string{s[start:i]}, parts...)
	}
	return strings.Join(parts, ",")
}

func ParseBytesString(s string) int64 {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" || s == "-" || s == "0" {
		return 0
	}

	var multiplier int64 = 1
	switch {
	case strings.HasSuffix(s, "tb"):
		multiplier = 1024 * 1024 * 1024 * 1024
		s = strings.TrimSuffix(s, "tb")
	case strings.HasSuffix(s, "gb"):
		multiplier = 1024 * 1024 * 1024
		s = strings.TrimSuffix(s, "gb")
	case strings.HasSuffix(s, "mb"):
		multiplier = 1024 * 1024
		s = strings.TrimSuffix(s, "mb")
	case strings.HasSuffix(s, "kb"):
		multiplier = 1024
		s = strings.TrimSuffix(s, "kb")
	case strings.HasSuffix(s, "b"):
		s = strings.TrimSuffix(s, "b")
	}

	s = strings.TrimSpace(s)
	val, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return int64(val * float64(multiplier))
}

func IsValidString(v interface{}) bool {
	str, ok := v.(string)
	return ok && str != ""
}

// ParentChunkID returns the deterministic parent row identifier. NUL
// separators make the dataset, document, and parent-text boundaries
// unambiguous.
func ParentChunkID(datasetID, docID, mom, imageIdentity string) string {
	hasher := xxhash.New()
	_, _ = hasher.WriteString(datasetID)
	_, _ = hasher.Write([]byte{0})
	_, _ = hasher.WriteString(docID)
	_, _ = hasher.Write([]byte{0})
	_, _ = hasher.WriteString(mom)
	if imageIdentity != "" {
		_, _ = hasher.Write([]byte{0})
		_, _ = hasher.WriteString(imageIdentity)
	}
	return fmt.Sprintf("%016x", hasher.Sum64())
}

// ChunkID generates a deterministic chunk identifier matching Python's:
//
//	xxhash.xxh64((content_with_weight + str(doc_id)).encode("utf-8", "surrogatepass")).hexdigest()
//
// The concatenation inside the hash is text+docID (matching Python); the
// parameter order is (docID, text) so the scope/identity argument comes first.
// This is the single shared implementation used by the ingestion pipeline (for
// image object keys and index document ids) and by the API (for directly
// created chunks), so the two paths always produce the same id from the same
// (docID, text) pair.
func ChunkID(docID, text string) string {
	return fmt.Sprintf("%016x", xxhash.Sum64String(text+docID))
}

// FirstNonEmpty returns the first value that is non-empty after trimming,
// trimmed. Trimming the returned value means callers receive a normalized result
// and need not TrimSpace again at every use site. Used as a generic
// settings/value precedence helper across the codebase.
func FirstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
