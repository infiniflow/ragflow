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

package opensearch

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newMappingServer answers index existence, mapping reads and mapping writes
// for one index and records the properties sent to _mapping.
type mappingServer struct {
	index       string
	exists      bool
	properties  map[string]interface{}
	putBodies   []map[string]interface{}
	createdBody []byte
}

func (m *mappingServer) start(t *testing.T) *Engine {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodHead && r.URL.Path == "/"+m.index:
			if m.exists {
				w.WriteHeader(http.StatusOK)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
		case r.Method == http.MethodPut && r.URL.Path == "/"+m.index:
			m.createdBody, _ = io.ReadAll(r.Body)
			m.exists = true
			m.properties = map[string]interface{}{}
			_, _ = w.Write([]byte(`{"acknowledged":true}`))
		case r.Method == http.MethodGet && r.URL.Path == "/"+m.index+"/_mapping":
			w.Header().Set("Content-Type", "application/json")
			payload := map[string]interface{}{
				m.index: map[string]interface{}{
					"mappings": map[string]interface{}{"properties": m.properties},
				},
			}
			_ = json.NewEncoder(w).Encode(payload)
		case r.Method == http.MethodPut && r.URL.Path == "/"+m.index+"/_mapping":
			body, _ := io.ReadAll(r.Body)
			var payload map[string]interface{}
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Errorf("mapping body is not JSON: %v", err)
			}
			m.putBodies = append(m.putBodies, payload)
			_, _ = w.Write([]byte(`{"acknowledged":true}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.Error(w, "unexpected", http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return newTestEngine(t, server.URL)
}

// A model whose dimension the packaged templates do not list would have its
// vector field stored as a plain numeric field; the store must map it
// explicitly as a knn_vector of the requested dimension.
func TestCreateChunkStoreMapsMissingVectorField(t *testing.T) {
	m := &mappingServer{
		index:      "ragflow_tenant",
		exists:     true,
		properties: map[string]interface{}{"tag_feas": map[string]interface{}{"type": "rank_features"}},
	}
	engine := m.start(t)

	if err := engine.CreateChunkStore(t.Context(), "ragflow_tenant", "kb-1", 64, "", ""); err != nil {
		t.Fatalf("CreateChunkStore: %v", err)
	}
	if len(m.putBodies) != 1 {
		t.Fatalf("mapping updates = %d, want 1", len(m.putBodies))
	}
	props, _ := m.putBodies[0]["properties"].(map[string]interface{})
	field, ok := props["q_64_vec"].(map[string]interface{})
	if !ok {
		t.Fatalf("mapping update has no q_64_vec property: %#v", m.putBodies[0])
	}
	if field["type"] != "knn_vector" || field["dimension"] != float64(64) || field["index"] != true {
		t.Fatalf("q_64_vec property = %#v, want an indexed 64-dimension knn_vector", field)
	}
}

// An index already carrying the requested knn_vector field needs no mapping
// update.
func TestCreateChunkStoreKeepsCompatibleVectorField(t *testing.T) {
	m := &mappingServer{
		index:  "ragflow_tenant",
		exists: true,
		properties: map[string]interface{}{
			"q_64_vec": map[string]interface{}{"type": "knn_vector", "dimension": float64(64), "index": true},
		},
	}
	engine := m.start(t)

	if err := engine.CreateChunkStore(t.Context(), "ragflow_tenant", "kb-1", 64, "", ""); err != nil {
		t.Fatalf("CreateChunkStore: %v", err)
	}
	if len(m.putBodies) != 0 {
		t.Fatalf("mapping updates = %d, want none for a compatible field", len(m.putBodies))
	}
}

// A field mapped with the wrong type or dimension cannot be changed in place,
// so the switch must be rejected before the binding moves.
func TestCreateChunkStoreRejectsIncompatibleVectorField(t *testing.T) {
	cases := []struct {
		name     string
		property map[string]interface{}
		want     string
	}{
		{
			name:     "plain_float_field",
			property: map[string]interface{}{"type": "float"},
			want:     "not a 64-dimension knn_vector",
		},
		{
			name:     "other_dimension",
			property: map[string]interface{}{"type": "knn_vector", "dimension": float64(384), "index": true},
			want:     "with 384 dimensions, not 64",
		},
		{
			name:     "unindexed",
			property: map[string]interface{}{"type": "knn_vector", "dimension": float64(64), "index": false},
			want:     "index: false",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := &mappingServer{
				index:      "ragflow_tenant",
				exists:     true,
				properties: map[string]interface{}{"q_64_vec": tc.property},
			}
			engine := m.start(t)

			err := engine.CreateChunkStore(t.Context(), "ragflow_tenant", "kb-1", 64, "", "")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CreateChunkStore error = %v, want a failure containing %q", err, tc.want)
			}
			if len(m.putBodies) != 0 {
				t.Fatalf("mapping updates = %d, want none for an incompatible field", len(m.putBodies))
			}
		})
	}
}

// A freshly created index also gets the explicit vector mapping: the packaged
// mapping's dynamic templates do not cover every dimension.
func TestCreateChunkStoreMapsVectorFieldOnNewIndex(t *testing.T) {
	m := &mappingServer{index: "ragflow_tenant", exists: false}
	engine := m.start(t)

	if err := engine.CreateChunkStore(t.Context(), "ragflow_tenant", "kb-1", 64, "", ""); err != nil {
		t.Fatalf("CreateChunkStore: %v", err)
	}
	if len(m.createdBody) == 0 {
		t.Fatalf("index was not created")
	}
	if len(m.putBodies) != 1 {
		t.Fatalf("mapping updates = %d, want 1", len(m.putBodies))
	}
	props, _ := m.putBodies[0]["properties"].(map[string]interface{})
	if field, ok := props["q_64_vec"].(map[string]interface{}); !ok || field["type"] != "knn_vector" {
		t.Fatalf("mapping update = %#v, want q_64_vec as knn_vector", m.putBodies[0])
	}
}
