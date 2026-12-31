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

package filesystem

import (
	"context"
	"sync"
	"time"
)

// loadFilesystemConnectorCached caches the rebuilt connector (config decrypt +
// DB lookup) per sourceType for a short TTL so reading tens of thousands of
// files from a local source does not issue a SQLite query and credential decrypt
// per file. Call InvalidateFilesystemConnectorCache after source edits.
const filesystemConnectorCacheTTL = 30 * time.Second

type cachedFSConnector struct {
	connector *FilesystemConnector
	expiresAt time.Time
}

var fsConnectorCache sync.Map // sourceType -> cachedFSConnector

func loadFilesystemConnectorCached(ctx context.Context, sourceType string) (*FilesystemConnector, error) {
	if v, ok := fsConnectorCache.Load(sourceType); ok {
		if entry := v.(cachedFSConnector); time.Now().Before(entry.expiresAt) {
			return entry.connector, nil
		}
	}
	conn, err := loadFilesystemConnector(ctx, sourceType)
	if err != nil {
		return nil, err
	}
	fsConnectorCache.Store(sourceType, cachedFSConnector{connector: conn, expiresAt: time.Now().Add(filesystemConnectorCacheTTL)})
	return conn, nil
}

// InvalidateFilesystemConnectorCache drops cached connectors (one sourceType
// or all when empty).
func InvalidateFilesystemConnectorCache(sourceType string) {
	if sourceType == "" {
		fsConnectorCache.Range(func(k, _ any) bool {
			fsConnectorCache.Delete(k)
			return true
		})
		return
	}
	fsConnectorCache.Delete(sourceType)
}
