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

package infinity

import (
	"errors"
	"fmt"
	"io"
	"testing"

	"ragflow/internal/engine/types"

	infinity "github.com/infiniflow/infinity-go-sdk"
)

// TestParserIDFromChunks pins the table-parser detection that gates the
// chunk_data column reconcile: only a batch that carries chunk_data needs the
// parser-specific column, and any position in the batch counts (a mixed batch
// still writes chunk_data on the rows that have it).
func TestParserIDFromChunks(t *testing.T) {
	var nilMap map[string]interface{}

	tests := []struct {
		name   string
		chunks []map[string]interface{}
		want   string
	}{
		{name: "no chunks", chunks: nil, want: ""},
		{name: "plain chunk", chunks: []map[string]interface{}{{"id": "c1"}}, want: ""},
		{name: "nil chunk_data", chunks: []map[string]interface{}{{"chunk_data": nil}}, want: ""},
		{name: "typed nil chunk_data", chunks: []map[string]interface{}{{"chunk_data": nilMap}}, want: ""},
		{name: "empty chunk_data", chunks: []map[string]interface{}{{"chunk_data": map[string]interface{}{}}}, want: "table"},
		{
			name:   "table chunk after a plain chunk",
			chunks: []map[string]interface{}{{"id": "c1"}, {"chunk_data": map[string]interface{}{"rows": []interface{}{}}}},
			want:   "table",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := parserIDFromChunks(tc.chunks); got != tc.want {
				t.Fatalf("parserIDFromChunks() = %q, want %q", got, tc.want)
			}
		})
	}
}

// A connection-level insert failure leaves the outcome open, because the batch
// may have been written before the connection dropped; a server-side rejection
// stays a definite error so the caller can release its reservation.
func TestClassifyInsertError(t *testing.T) {
	cases := []struct {
		name        string
		err         error
		wantUnknown bool
	}{
		{
			name:        "dropped_connection",
			err:         infinity.NewInfinityException(int(infinity.ErrorCodeCantConnectServer), fmt.Sprintf("Failed to insert data: %v", io.ErrUnexpectedEOF)),
			wantUnknown: true,
		},
		{
			name:        "server_rejection",
			err:         infinity.NewInfinityException(int(infinity.ErrorCodeColumnNotExist), "Failed to insert data: column q_64_vec not found"),
			wantUnknown: false,
		},
		{
			// Thrift MISSING_RESULT: the insert call was sent but no result came
			// back, and the SDK reports it as a protocol error.
			name:        "missing_result_protocol_error",
			err:         infinity.NewInfinityException(int(infinity.ErrorCodeProtocolError), "Failed to insert data: TApplicationException{Message: Insert failed: unknown result, Type: 5}"),
			wantUnknown: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := classifyInsertError(tc.err)
			if got := errors.Is(err, types.ErrInsertOutcomeUnknown); got != tc.wantUnknown {
				t.Fatalf("errors.Is(err, ErrInsertOutcomeUnknown) = %v, want %v (err = %v)", got, tc.wantUnknown, err)
			}
			if !tc.wantUnknown && err != tc.err {
				t.Fatalf("classifyInsertError changed a definite rejection: got %v, want %v", err, tc.err)
			}
		})
	}
}
