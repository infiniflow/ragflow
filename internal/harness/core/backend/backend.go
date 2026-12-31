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

// Package filesystem provides file system abstractions for agent file operations.
package backend

// FileInfo provides information about a file.
type FileInfo struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	IsDir   bool   `json:"is_dir"`
	ModTime string `json:"mod_time"`
}

// Backend defines the interface for file system operations.
type Backend interface {
	Read(path string) (string, error)
	Write(path, content string) error
	Edit(path, old, new string) error
	Glob(pattern string) ([]string, error)
	Grep(pattern, path string) (string, error)
	Stat(path string) (*FileInfo, error)
	Mkdir(path string) error
	Remove(path string) error
	List(dir string) ([]FileInfo, error)
}

// Shell defines an interface for shell execution.
type Shell interface {
	Execute(command string) (string, error)
	ExecuteStreaming(command string) (<-chan string, error)
}

// MultiModalReader is an optional interface that backends can implement
// to support reading with offset/limit and multi-modal content detection.
type MultiModalReader interface {
	ReadBytes(path string, offset, limit int64) ([]byte, error)
	MimeType(path string) string // Returns content type hint (e.g., "text/plain", "image/png")
}
