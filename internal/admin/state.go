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
	"fmt"
	"ragflow/internal/common"
	"sync"
	"time"
)

// API server state

const defaultMaxServerStoreEntries = 1024

// ServerStore is a thread-safe global server status storage
type ServerStore struct {
	mu         sync.RWMutex
	servers    map[string]*common.BaseMessage // key: server_id
	maxEntries int
}

// GlobalServerStore is the global instance
var GlobalServerStore = &ServerStore{
	servers:    make(map[string]*common.BaseMessage),
	maxEntries: defaultMaxServerStoreEntries,
}

func (s *ServerStore) limit() int {
	if s.maxEntries <= 0 {
		return defaultMaxServerStoreEntries
	}
	return s.maxEntries
}

func (s *ServerStore) evictOldestLocked() {
	var (
		oldestKey string
		oldestTS  time.Time
		found     bool
	)
	for id, entry := range s.servers {
		var ts time.Time
		if entry != nil {
			ts = entry.Timestamp
		}
		if !found || ts.Before(oldestTS) || (ts.Equal(oldestTS) && id < oldestKey) {
			oldestKey = id
			oldestTS = ts
			found = true
		}
	}
	if found {
		delete(s.servers, oldestKey)
	}
}

// UpdateServerInfo updates or adds a server status
func (s *ServerStore) UpdateServerInfo(serverName string, status *common.BaseMessage) error {

	s.mu.Lock()
	defer s.mu.Unlock()

	switch status.ServerType {
	case common.ServerTypeAPI, common.ServerTypeIngestion, common.ServerTypeFileSyncer, common.ServerTypeChatter:
	default:
		return fmt.Errorf("unknown server type: %s", status.ServerType)
	}

	if s.servers == nil {
		s.servers = make(map[string]*common.BaseMessage)
	}
	if _, exists := s.servers[serverName]; !exists && len(s.servers) >= s.limit() {
		s.evictOldestLocked()
	}
	s.servers[serverName] = status

	return CheckClientStatus(serverName, status)
}

// GetServerInfo gets a single server status
func (s *ServerStore) GetServerInfo(serverName string) (*common.BaseMessage, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	status, ok := s.servers[serverName]
	return status, ok
}

// ListInfos gets all server infos
func (s *ServerStore) ListInfos() []*common.BaseMessage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]*common.BaseMessage, 0, len(s.servers))
	for _, status := range s.servers {
		result = append(result, status)
	}
	return result
}

// ListInfosByType gets server infos by type
func (s *ServerStore) ListInfosByType(serverType common.ServerType) []*common.BaseMessage {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]*common.BaseMessage, 0)
	for _, status := range s.servers {
		if status.ServerType == serverType {
			result = append(result, status)
		}
	}
	return result
}

// RemoveStatus removes a server status
func (s *ServerStore) RemoveStatus(serverID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.servers, serverID)
}

// CleanupStaleStatuses cleans up servers that haven't reported for a specified duration
func (s *ServerStore) CleanupStaleStatuses(maxAge time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for id, status := range s.servers {
		if now.Sub(status.Timestamp) > maxAge {
			delete(s.servers, id)
		}
	}
}
