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

package nats

import (
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
)

func startNatsServerAt(t *testing.T, port int, storeDir string) *server.Server {
	t.Helper()
	ns, err := server.NewServer(&server.Options{
		Host: "127.0.0.1", Port: port, JetStream: true, StoreDir: storeDir, NoLog: true, NoSigs: true,
	})
	if err != nil {
		t.Fatalf("create embedded NATS server: %v", err)
	}
	ns.Start()
	t.Cleanup(func() {
		ns.Shutdown()
		ns.WaitForShutdown()
	})
	if !ns.ReadyForConnections(10 * time.Second) {
		t.Fatal("embedded NATS server did not become ready")
	}
	return ns
}

// An outage longer than the client's default reconnect budget must not leave
// the process with a permanently closed connection.
func TestEngineReconnectsAfterOutageBeyondDefaultBudget(t *testing.T) {
	storeDir := t.TempDir()
	ns := startNatsServerAt(t, -1, storeDir)
	port := ns.Addr().(*net.TCPAddr).Port

	engine := NewNatsEngine("127.0.0.1", port)
	if err := engine.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	t.Cleanup(func() { _ = engine.Close() })

	// Count failed rounds and skip the 2s wait between them.
	var rounds atomic.Int64
	engine.nc.Opts.CustomReconnectDelayCB = func(int) time.Duration {
		rounds.Add(1)
		return 5 * time.Millisecond
	}

	ns.Shutdown()
	ns.WaitForShutdown()

	deadline := time.Now().Add(20 * time.Second)
	for rounds.Load() <= nats.DefaultMaxReconnect+5 {
		if engine.nc.IsClosed() {
			t.Fatalf("connection closed for good after %d reconnect rounds", rounds.Load())
		}
		if time.Now().After(deadline) {
			t.Fatalf("only %d reconnect rounds before the deadline", rounds.Load())
		}
		time.Sleep(5 * time.Millisecond)
	}

	startNatsServerAt(t, port, storeDir)
	for engine.CheckStatus() != "CONNECTED" {
		if time.Now().After(deadline) {
			t.Fatalf("status = %s after the server came back, want CONNECTED", engine.CheckStatus())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := engine.jetStream.AccountInfo(t.Context()); err != nil {
		t.Fatalf("JetStream unusable after reconnecting: %v", err)
	}
}
