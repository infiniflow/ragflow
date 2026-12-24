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

package wikisearch

import "sync"

var (
	svcMu   sync.RWMutex
	svcInst Service
)

// SetService installs the (production or test) wiki-search service singleton.
// Passing nil reverts to "not configured" (GetService returns nil), which is the
// pre-wiring state: the wiki_query tool then returns an empty result so the agent
// falls back to hybrid search.
func SetService(s Service) {
	svcMu.Lock()
	defer svcMu.Unlock()
	svcInst = s
}

// GetService returns the installed wiki-search service. It may be nil until
// SetService is called during server bootstrap.
func GetService() Service {
	svcMu.RLock()
	defer svcMu.RUnlock()
	return svcInst
}
