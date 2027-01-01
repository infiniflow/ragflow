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

//go:build desktop

package config

import (
	"runtime"
	"testing"

	"github.com/spf13/viper"
)

func TestDesktopIngestorAndInternalHTTPDefaults(t *testing.T) {
	const total, avail = uint64(32 << 30), uint64(24 << 30)
	wantW, wantP, wantK := DeriveDesktopIngestConcurrency(total, avail, runtime.GOMAXPROCS(0))

	// Shipped stock YAML defaults (1/2/1) get lifted on a roomy host.
	stock := &Config{}
	vs := viper.New()
	vs.Set("ingestor", map[string]any{"concurrent_workers": 1, "page_concurrency": 2, "inference_concurrency": 1})
	if err := stock.ParseIngestorConfig(vs); err != nil {
		t.Fatal(err)
	}
	if err := stock.ParseSyncerConfig(viper.New()); err != nil {
		t.Fatal(err)
	}
	applyDesktopIngestorBudget(stock, total, avail)

	if w, err := stock.GetIngestorConcurrentWorkers(); err != nil || w != wantW || wantW <= 1 {
		t.Fatalf("stock workers lifted to %d (err=%v), want %d (>1)", w, err, wantW)
	}
	if pc, err := stock.GetIngestorPageConcurrency(); err != nil || pc != wantP {
		t.Fatalf("page_concurrency = %d (err=%v), want %d", pc, err, wantP)
	}
	if k, _, err := stock.GetDeepDocInferenceConcurrency(nil); err != nil || k != wantK {
		t.Fatalf("inference K = %d (err=%v), want %d", k, err, wantK)
	}
	if host, port, err := stock.GetIngestorHostConfig(); err != nil || host != "127.0.0.1" || port <= 0 {
		t.Fatalf("ingestor endpoint = %s:%d err=%v", host, port, err)
	}
	if shost, sport, err := stock.GetIngestorHost(); err != nil || shost != "127.0.0.1" || sport <= 0 {
		t.Fatalf("syncer endpoint = %s:%d err=%v", shost, sport, err)
	}

	// Non-stock explicit YAML values (3 workers, 5 pages, 6 inference) survive.
	explicit := &Config{}
	ve := viper.New()
	ve.Set("ingestor", map[string]any{"concurrent_workers": 3, "page_concurrency": 5, "inference_concurrency": 6})
	if err := explicit.ParseIngestorConfig(ve); err != nil {
		t.Fatal(err)
	}
	applyDesktopIngestorBudget(explicit, total, avail)
	if w, _ := explicit.GetIngestorConcurrentWorkers(); w != 3 {
		t.Fatalf("explicit workers = %d, want 3", w)
	}
	if pc, _ := explicit.GetIngestorPageConcurrency(); pc != 5 {
		t.Fatalf("explicit page = %d, want 5", pc)
	}
	if k, _, _ := explicit.GetDeepDocInferenceConcurrency(nil); k != 6 {
		t.Fatalf("explicit inference K = %d, want 6", k)
	}
}
