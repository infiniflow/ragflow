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

package admin

import (
	"reflect"
	"testing"
	"time"
)

func TestFilterServicesByType(t *testing.T) {
	services := []ServiceStatus{
		newServiceStatus("database", "mysql", "127.0.0.1", 3306, "alive", time.Now(), ""),
		newServiceStatus("doc_engine", "infinity", "127.0.0.1", 23817, "alive", time.Now(), ""),
		newServiceStatus("cache", "kvrocks", "127.0.0.1", 6379, "alive", time.Now(), ""),
		newServiceStatus("doc_engine", "infinity-replica", "127.0.0.2", 23817, "timeout", time.Now(), ""),
	}

	got := filterServicesByType(services, "doc_engine")
	want := []ServiceStatus{services[1], services[3]}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("doc_engine filter = %+v, want %+v", got, want)
	}

	if got := filterServicesByType(services, "storage_engine"); got != nil {
		t.Errorf("missing type = %+v, want nil", got)
	}

	// The handler rejects an empty type before reaching the filter; the
	// filter itself matches nothing rather than returning everything.
	if got := filterServicesByType(services, ""); got != nil {
		t.Errorf("empty type = %+v, want nil", got)
	}

	if got := filterServicesByType(nil, "database"); got != nil {
		t.Errorf("nil input = %+v, want nil", got)
	}
}
