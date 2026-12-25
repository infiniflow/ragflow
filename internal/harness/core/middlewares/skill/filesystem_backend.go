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

package skill

import (
	"os"
	"path/filepath"
)

// OSFileSystemBackend implements FileSystemBackend using the OS filesystem.
type OSFileSystemBackend struct {
	baseDir string
}

// NewOSFileSystemBackend creates a new OSFileSystemBackend.
func NewOSFileSystemBackend(baseDir string) *OSFileSystemBackend {
	return &OSFileSystemBackend{baseDir: baseDir}
}

func (b *OSFileSystemBackend) Read(path string) (string, error) {
	data, err := os.ReadFile(b.resolve(path))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (b *OSFileSystemBackend) List() ([]string, error) {
	entries, err := os.ReadDir(b.baseDir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".md" {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

func (b *OSFileSystemBackend) Exists(path string) bool {
	_, err := os.Stat(b.resolve(path))
	return err == nil
}

func (b *OSFileSystemBackend) resolve(path string) string {
	if b.baseDir == "" {
		return path
	}
	return b.baseDir + "/" + path
}
