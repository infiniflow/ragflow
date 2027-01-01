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

// JSONParser handles JSON, JSON Lines, and Docling document exports.

package parser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"ragflow/internal/parser/charset"
)

// JSONParser handles JSON / JSONL / LDJSON files.
type JSONParser struct {
	charsetLanguage
}

func NewJSONParser() *JSONParser {
	return &JSONParser{}
}

func (p *JSONParser) String() string {
	return "JSONParser"
}

// ParseWithResult reads JSON Lines one value per line, and detects the shape
// of other JSON input before building text items.
func (p *JSONParser) ParseWithResult(ctx context.Context, filename string, data []byte) ParseResult {
	decoded, encName := charset.DecodeToUTF8(data, "application/json", p.language)
	file := map[string]any{
		"name":     filename,
		"size":     len(data),
		"encoding": encName,
	}
	text := string(bytes.TrimSpace(decoded))
	if text == "" {
		return ParseResult{
			File: file,
			JSON: []DocItem{NewTextJSONItem("")},
		}
	}

	var items []map[string]any
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".jsonl", ".ldjson":
		// Read the file as a stream of values first, so a pretty-printed value
		// among compact lines is kept. When the stream has a malformed value,
		// fall back to one value per line, which skips the lines that do not
		// parse. A line can hold any JSON value, including an array or scalar.
		items = parseJSONStream(text, false)
		if items == nil {
			items = parseJSONLines(text)
		}
	}
	if items == nil {
		items = parseJSONContent(text, file)
	}
	if items == nil {
		items = []map[string]any{{"text": "", "doc_type_kwd": "text"}}
	}
	return ParseResult{
		File: file,
		JSON: MapsToItems(items),
	}
}

// parseJSONContent detects the JSON shape and dispatches.
func parseJSONContent(text string, file map[string]any) []map[string]any {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return nil
	}

	// A single array expands into items. If another value follows, the
	// entire array is the first record of a possible stream.
	if strings.HasPrefix(trimmed, "[") {
		if value, err := decodeOrderedJSON([]byte(trimmed)); err == nil {
			arr, _ := value.([]any)
			return jsonArrayItems(arr)
		}
	}

	// Check the framing before building a map for a single object.
	if strings.HasPrefix(trimmed, "{") {
		if !json.Valid([]byte(trimmed)) {
			// Values written one after another, such as pretty-printed objects
			// from `jq '.[]'`, span several lines each, so read them as a stream
			// before trying one value per line.
			if items := parseJSONStream(trimmed, false); items != nil {
				return items
			}
			if isJSONL(trimmed) {
				if items := parseJSONLines(trimmed); items != nil {
					return items
				}
			}
			return []map[string]any{{"text": trimmed, "doc_type_kwd": "text"}}
		}
		// Scan raw tokens for out-of-range numbers BEFORE decoding into a map:
		// decoding would overwrite an earlier overflowing number with a later
		// duplicate key, hiding it from a post-decode check.
		if !jsonNumbersInFloat64Range([]byte(trimmed)) {
			return []map[string]any{{"text": trimmed, "doc_type_kwd": "text"}}
		}
		obj, ok := parseSingleJSONObjectValue(trimmed)
		if !ok {
			return []map[string]any{{"text": trimmed, "doc_type_kwd": "text"}}
		}
		if items, ok := parseDoclingJSONItems(obj); ok {
			if pageCount := doclingPageCount([]doclingDocument{{JSONContent: obj}}, 0); pageCount <= doclingMaxSourcePageCount {
				file["page_count"] = pageCount
			}
			return items
		}
		// The map above is decoded from the same valid object, so this decode
		// cannot fail; it keeps the members in the order the file wrote them.
		value, _ := decodeOrderedJSON([]byte(trimmed))
		return []map[string]any{jsonValueItem(value)}
	}

	// The output of `jq '.[]'` can also start with an array or scalar.
	// Keep a lone scalar or malformed input as written.
	if items := parseJSONStream(trimmed, true); len(items) > 1 {
		return items
	}
	return []map[string]any{{"text": trimmed, "doc_type_kwd": "text"}}
}

// isJSONL returns true when the content looks like newline-delimited
// JSON (multiple lines each starting with '{').
func isJSONL(text string) bool {
	objCount := 0
	for line := range strings.Lines(text) {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "{") {
			objCount++
			if objCount >= 2 {
				return true
			}
		}
	}
	return false
}

// jsonArrayItems emits one item per element of a standalone array.
func jsonArrayItems(arr []any) []map[string]any {
	if len(arr) == 0 {
		return nil
	}
	items := make([]map[string]any, 0, len(arr))
	for _, elem := range arr {
		items = append(items, jsonValueItem(elem))
	}
	return items
}

// parseSingleJSONObjectValue unmarshals one JSON object with the
// number-preserving decoder, returning (value, true) on success.
func parseSingleJSONObjectValue(text string) (map[string]any, bool) {
	var obj map[string]any
	if err := unmarshalJSON([]byte(text), &obj); err != nil {
		return nil, false
	}
	return obj, true
}

// parseJSONStream reads JSON values separated only by whitespace, whatever
// their line breaks, and emits one item per value. It returns nil when the
// text is not such a stream. text is trimmed, so input left after a value
// starts another value, and a value cut off by the end of the text is an error.
func parseJSONStream(text string, requireSeparator bool) []map[string]any {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var items []map[string]any
	for decoder.InputOffset() < int64(len(text)) {
		val, err := decodeJSONValue(decoder)
		if err != nil {
			return nil
		}
		// The decoder accepts adjacent tokens. When inferring a stream from
		// an array or scalar, don't split malformed input like 01 into records.
		end := decoder.InputOffset()
		if requireSeparator && end < int64(len(text)) && !strings.ContainsRune(" \t\r\n", rune(text[end])) {
			return nil
		}
		items = append(items, jsonValueItem(val))
	}
	return items
}

// jsonValueItem renders one decoded JSON value as a text item: a string as
// itself, anything else re-encoded.
func jsonValueItem(val any) map[string]any {
	if s, ok := val.(string); ok {
		return map[string]any{"text": s, "doc_type_kwd": "text"}
	}
	b, err := marshalJSON(val)
	if err != nil {
		return map[string]any{"text": fmt.Sprintf("%v", val), "doc_type_kwd": "text"}
	}
	return map[string]any{"text": string(b), "doc_type_kwd": "text"}
}

// parseJSONLines parses line-delimited JSON. Each non-empty line is
// independently unmarshalled; lines that fail to parse are skipped.
func parseJSONLines(text string) []map[string]any {
	var items []map[string]any
	for line := range strings.Lines(text) {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		val, err := decodeOrderedJSON([]byte(line))
		if err != nil {
			// Unparseable line — skip, matching Python behaviour.
			continue
		}
		items = append(items, jsonValueItem(val))
	}
	return items
}

// jsonNumbersInFloat64Range scans every numeric literal in raw JSON, checking
// it against the float64 range BEFORE map construction. The old float64 probe
// rejected documents containing a number like 1e400; decoding first would let
// a duplicate key overwrite that number, so the check must see the raw bytes.
// A byte scan with a string-state machine avoids the per-token interface
// allocations of json.Decoder.Token(); json.Valid already guarantees syntax.
func jsonNumbersInFloat64Range(data []byte) bool {
	inString, escaped := false, false
	for i := 0; i < len(data); {
		c := data[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			i++
			continue
		}
		if c == '"' {
			inString = true
			i++
			continue
		}
		if c == '-' || (c >= '0' && c <= '9') {
			start := i
			i++ // sign or first digit
			for i < len(data) {
				ch := data[i]
				if (ch >= '0' && ch <= '9') || ch == '.' || ch == 'e' || ch == 'E' || ch == '+' || ch == '-' {
					i++
				} else {
					break
				}
			}
			if _, err := strconv.ParseFloat(string(data[start:i]), 64); err != nil {
				return false
			}
			continue
		}
		i++
	}
	return true
}

// unmarshalJSON is json.Unmarshal with each number kept as written, as a
// json.Number. Decoded into a float64, an id above 2^53 changed digits
// (12345678901234567890 became 12345678901234567000) and 1.50 became 1.5.
// Data after the value is an error, as it is for json.Unmarshal.
func unmarshalJSON(data []byte, v any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(v); err != nil {
		return err
	}
	// Reject trailing data at its opening byte without decoding/allocating the
	// trailing value (Token() would decode it). InputOffset is the byte count
	// consumed by Decode; anything but JSON whitespace after it is trailing data.
	if len(bytes.TrimSpace(data[decoder.InputOffset():])) > 0 {
		return errors.New("json: data after the top-level value")
	}
	return nil
}

// jsonObject is a decoded JSON object that keeps its members in the order the
// file wrote them. Decoded into a Go map, an object is re-encoded sorted by
// key, so a record's "answer" came before its "question".
type jsonObject []jsonMember

type jsonMember struct {
	key   string
	value any
}

// decodeOrderedJSON decodes one JSON value, keeping object member order and
// each number as written. Data after the value is an error.
func decodeOrderedJSON(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := decodeJSONValue(decoder)
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(data[decoder.InputOffset():])) > 0 {
		return nil, errors.New("json: data after the top-level value")
	}
	return value, nil
}

// decodeJSONValue reads the next value from decoder, which must have UseNumber
// set: an object as a jsonObject, an array as []any, a scalar as decoded by
// encoding/json. A repeated key keeps its first position and its last value,
// as a Python dict does.
func decodeJSONValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		object := jsonObject{}
		positions := make(map[string]int)
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			key, _ := keyToken.(string)
			value, err := decodeJSONValue(decoder)
			if err != nil {
				return nil, err
			}
			if i, ok := positions[key]; ok {
				object[i].value = value
				continue
			}
			positions[key] = len(object)
			object = append(object, jsonMember{key: key, value: value})
		}
		// The closing '}'.
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return object, nil
	case json.Delim('['):
		array := []any{}
		for decoder.More() {
			value, err := decodeJSONValue(decoder)
			if err != nil {
				return nil, err
			}
			array = append(array, value)
		}
		// The closing ']'.
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		return array, nil
	default:
		return token, nil
	}
}

// marshalJSON encodes a decoded value without HTML escaping, writing object
// members in their decoded order. json.Marshal writes <, > and & as \u003c,
// \u003e and \u0026, which is meant for embedding in HTML and garbles the
// text a chunk is searched and read as.
func marshalJSON(v any) ([]byte, error) {
	var out, scalar bytes.Buffer
	encoder := json.NewEncoder(&scalar)
	encoder.SetEscapeHTML(false)
	var write func(any) error
	write = func(v any) error {
		switch v := v.(type) {
		case jsonObject:
			out.WriteByte('{')
			for i, member := range v {
				if i > 0 {
					out.WriteByte(',')
				}
				if err := write(member.key); err != nil {
					return err
				}
				out.WriteByte(':')
				if err := write(member.value); err != nil {
					return err
				}
			}
			out.WriteByte('}')
		case []any:
			out.WriteByte('[')
			for i, element := range v {
				if i > 0 {
					out.WriteByte(',')
				}
				if err := write(element); err != nil {
					return err
				}
			}
			out.WriteByte(']')
		default:
			scalar.Reset()
			if err := encoder.Encode(v); err != nil {
				return err
			}
			out.Write(bytes.TrimSuffix(scalar.Bytes(), []byte("\n")))
		}
		return nil
	}
	if err := write(v); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
