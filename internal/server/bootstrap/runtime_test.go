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

//go:build !ee

package bootstrap

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/server"
)

func TestStartHeartbeatDoesNotReportInCommunityEdition(t *testing.T) {
	var reports atomic.Int32
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reports.Add(1)
		fmt.Fprintf(w, `{"code":%d}`, common.CodeLicenseValid)
	}))
	defer httpServer.Close()
	_, portText, err := net.SplitHostPort(httpServer.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "service_conf.yaml")
	if err := os.WriteFile(configPath, []byte("{}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("RAGFLOW_ADMIN_HOST", "127.0.0.1")
	t.Setenv("RAGFLOW_ADMIN_HTTP_PORT", portText)
	if err := server.Init(configPath); err != nil {
		t.Fatal(err)
	}
	for _, serverType := range []common.ServerType{
		common.ServerTypeAPI,
		common.ServerTypeIngestion,
		common.ServerTypeFileSyncer,
		common.ServerTypeChatter,
	} {
		t.Run(string(serverType), func(t *testing.T) {
			if task := StartHeartbeat(serverType, "test-server", port, time.Hour); task != nil {
				task.Stop()
				task.Wait()
				t.Fatal("community heartbeat reporter started")
			}
		})
	}
	if got := reports.Load(); got != 0 {
		t.Fatalf("heartbeat reports = %d, want 0", got)
	}
}

// freeLocalAddr returns a localhost TCP address on an OS-assigned ephemeral
// port. The kernel reserves it until the returned listener is closed, so we
// only use it to learn a free port and then close it so startPProf can bind it.
func freeLocalAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("freeLocalAddr: listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// probeReachable reports whether the pprof index endpoint at url answers 200.
// It dials directly (no proxy) so an ambient HTTP_PROXY cannot fake a negative.
func probeReachable(url string) bool {
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Get(url)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// TestStartPProfOpensEndpointWhenEnabled pins the happy path: with a free
// address, startPProf must actually bind and serve /debug/pprof/.
func TestStartPProfOpensEndpointWhenEnabled(t *testing.T) {
	addr := freeLocalAddr(t)
	t.Setenv("RAGFLOW_PPROF_ADDR", addr)
	if err := StartPProf(); err != nil {
		t.Fatalf("StartPProf() unexpected error: %v", err)
	}
	url := "http://" + addr + "/debug/pprof/"
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if probeReachable(url) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("pprof endpoint %s not reachable after startPProf", url)
}

// TestStartPProfBindFailureIsNonFatal pins the error path (adversarial): when
// the port is taken, StartPProf must return ErrPProfBindFailed and must NOT
// panic or exit the process. A wrong implementation that swallows the error or
// calls os.Exit would fail (process dies / wrong error type).
func TestStartPProfBindFailureIsNonFatal(t *testing.T) {
	addr := freeLocalAddr(t)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("pre-occupy listen: %v", err)
	}
	defer ln.Close()
	t.Setenv("RAGFLOW_PPROF_ADDR", addr)
	err = StartPProf()
	if !errors.Is(err, ErrPProfBindFailed) {
		t.Fatalf("StartPProf on occupied %q = %v, want ErrPProfBindFailed", addr, err)
	}
}
