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
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
)

// DecodeJSONWithNumber decodes JSON from r into v, preserving every number as
// json.Number. Go's default decoding into interface{} produces float64, which
// silently rounds integers beyond 53 bits; metadata values include external
// IDs of that size, so generic metadata payloads must decode with UseNumber.
func DecodeJSONWithNumber(r io.Reader, v any) error {
	dec := json.NewDecoder(r)
	dec.UseNumber()
	return dec.Decode(v)
}

// UnmarshalJSONWithNumber is DecodeJSONWithNumber for an in-memory buffer.
// Like json.Unmarshal it rejects trailing data after the first JSON value;
// trailing whitespace is allowed.
func UnmarshalJSONWithNumber(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := dec.Decode(v); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		if err == nil {
			return fmt.Errorf("invalid character after top-level value")
		}
		return err
	}
	return nil
}

// MetadataValueString renders a metadata scalar for summary keys, flattened
// metadata maps, filter comparisons and string-normalized updates.
//
// Numeric json.Number values render in a canonical positional decimal form
// (exact for large integers, no exponent for bounded literals, equivalent
// spellings such as 1, 1.0 and 1e0 share one form) so lookups and comparisons
// keep numeric equivalence without passing through float64. String values are
// returned unchanged; integers render with strconv; floats use positional
// decimal notation instead of the scientific form fmt's %v (%g) produces for
// large values.
func MetadataValueString(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	case json.Number:
		if canonical, ok := canonicalMetadataNumber(v.String()); ok {
			return canonical
		}
		return v.String()
	case bool:
		if v {
			return "true"
		}
		return "false"
	case int:
		return strconv.Itoa(v)
	case int8:
		return strconv.FormatInt(int64(v), 10)
	case int16:
		return strconv.FormatInt(int64(v), 10)
	case int32:
		return strconv.FormatInt(int64(v), 10)
	case int64:
		return strconv.FormatInt(v, 10)
	case uint:
		return strconv.FormatUint(uint64(v), 10)
	case uint8:
		return strconv.FormatUint(uint64(v), 10)
	case uint16:
		return strconv.FormatUint(uint64(v), 10)
	case uint32:
		return strconv.FormatUint(uint64(v), 10)
	case uint64:
		return strconv.FormatUint(v, 10)
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}
