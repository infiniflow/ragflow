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

package connector

import "sync"

// FilesystemSnapshotView is an immutable per-connector snapshot of the latest
// scan, published so the sync identity policy and preview/status endpoints can
// map SourceIDs and locators to content hashes and known skip reasons.
type FilesystemSnapshotView struct {
	Root        string
	Entries     []FilesystemSnapshotItem
	ByRel       map[string]FilesystemSnapshotItem
	BySourceID  map[string]FilesystemSnapshotItem
	PresentRels map[string]bool // all non-ignored regular files on disk (emitted or skipped)
}

type FilesystemSnapshotItem struct {
	Rel         string
	SourceID    string
	ContentHash string
	Size        int64
	SkipCode    string
}

var snapshotRegistry sync.Map // key: connectorID or "root:"+root -> *FilesystemSnapshotView

func recordFilesystemSnapshot(connectorID, root string, entries []filesystemEntry) *FilesystemSnapshotView {
	view := &FilesystemSnapshotView{
		Root:        root,
		Entries:     make([]FilesystemSnapshotItem, 0, len(entries)),
		ByRel:       make(map[string]FilesystemSnapshotItem, len(entries)),
		BySourceID:  make(map[string]FilesystemSnapshotItem, len(entries)),
		PresentRels: make(map[string]bool, len(entries)),
	}
	for _, e := range entries {
		item := FilesystemSnapshotItem{
			Rel: e.rel, SourceID: e.identity, ContentHash: e.contentHash, Size: e.size, SkipCode: e.skipCode,
		}
		view.Entries = append(view.Entries, item)
		view.ByRel[e.rel] = item
		if e.identity != "" {
			view.BySourceID[e.identity] = item
		}
		view.PresentRels[e.rel] = true
	}
	if connectorID != "" {
		snapshotRegistry.Store(connectorID, view)
	}
	if root != "" {
		snapshotRegistry.Store("root:"+root, view)
	}
	return view
}

// GetFilesystemSnapshot returns the latest scan snapshot for a connector (or
// by root when connectorID is unknown).
func GetFilesystemSnapshot(connectorID, root string) *FilesystemSnapshotView {
	if connectorID != "" {
		if v, ok := snapshotRegistry.Load(connectorID); ok {
			return v.(*FilesystemSnapshotView)
		}
	}
	if root != "" {
		if v, ok := snapshotRegistry.Load("root:" + root); ok {
			return v.(*FilesystemSnapshotView)
		}
	}
	return nil
}
