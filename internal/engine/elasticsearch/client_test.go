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

package elasticsearch

import (
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/spf13/viper"

	"ragflow/internal/server/config"
)

// The certificate of an httptest server comes from an authority that no system trusts.
func TestNewEngineVerifyCerts(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Elastic-Product", "Elasticsearch")
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/_cat/indices/") {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		_, _ = w.Write([]byte(`{"acknowledged":true}`))
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	t.Cleanup(server.Close)

	for name, tc := range map[string]struct {
		es          map[string]any
		wantRefusal bool
	}{
		"not set": {es: map[string]any{"hosts": server.URL}},
		"false":   {es: map[string]any{"hosts": server.URL, "verify_certs": false}},
		"true":    {es: map[string]any{"hosts": server.URL, "verify_certs": true}, wantRefusal: true},
	} {
		t.Run(name, func(t *testing.T) {
			v := viper.New()
			v.Set("es", tc.es)
			cfg := &config.Config{}
			if err := cfg.ParseDocEngineConfig(v); err != nil {
				t.Fatal(err)
			}

			_, err := NewEngine(t.Context(), cfg.GetElasticsearchConfig())
			var certErr *tls.CertificateVerificationError
			if tc.wantRefusal && !errors.As(err, &certErr) {
				t.Fatalf("NewEngine() error = %v, want a certificate verification error", err)
			}
			if !tc.wantRefusal && err != nil {
				t.Fatalf("NewEngine() error = %v, want a connection", err)
			}
		})
	}
}
