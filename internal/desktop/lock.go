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

package desktop

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const dataDirLockName = ".ragflow-desktop.lock"

// ErrDataDirLocked reports that another running process already holds this
// data directory's exclusive lock.
var ErrDataDirLocked = errors.New("desktop data directory is already in use by another process")

// DataDirLock holds the OS-level exclusive lock on a data directory for the
// lifetime of the process. The kernel releases the lock automatically when the
// process exits or is killed, so a crash never leaves a stale lock.
type DataDirLock struct {
	file *os.File
	path string
}

// LockDataDir acquires the exclusive lock on dataDir without blocking. A second
// desktop instance pointed at the same directory gets ErrDataDirLocked instead
// of corrupting SQLite, Badger, JetStream or Infinity alongside the first one.
func LockDataDir(dataDir string) (*DataDirLock, error) {
	path := filepath.Join(dataDir, dataDirLockName)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open data directory lock %s: %w", path, err)
	}
	if err := lockExclusiveNonBlocking(f); err != nil {
		_ = f.Close()
		if errors.Is(err, errLockContended) {
			return nil, fmt.Errorf("%w: %s (close the other window or point this one at a different data directory)", ErrDataDirLocked, dataDir)
		}
		return nil, fmt.Errorf("lock data directory %s: %w", dataDir, err)
	}
	_ = f.Truncate(0)
	_, _ = f.WriteString(fmt.Sprintf("pid=%d\n", os.Getpid()))
	_ = f.Sync()
	return &DataDirLock{file: f, path: path}, nil
}

// Close releases the lock. The lock file itself stays on disk so another
// process cannot unlink-and-recreate it while a third process still locks the
// old inode.
func (l *DataDirLock) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	err := unlockFile(l.file)
	_ = l.file.Close()
	l.file = nil
	if err != nil && !strings.Contains(err.Error(), "not locked") {
		return err
	}
	return nil
}
