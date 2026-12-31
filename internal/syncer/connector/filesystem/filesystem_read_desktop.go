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
	"io"
	"os"
)

// verifiedFileReader wraps an open source file so that when the reader reaches
// EOF it re-stats BOTH the open inode and the current path: if the file was
// modified in place or replaced by an atomic rename during the read, the
// terminal Read returns ErrSourceFileChangedDuringRead instead of io.EOF, so
// io.ReadAll never hands the parser torn bytes.
type verifiedFileReader struct {
	file    *os.File
	absPath string
	before  os.FileInfo
	termErr error
}

func newVerifiedFileReader(file *os.File, absPath string, before os.FileInfo) *verifiedFileReader {
	return &verifiedFileReader{file: file, absPath: absPath, before: before}
}

func (r *verifiedFileReader) unchanged() bool {
	fInfo, err := r.file.Stat()
	if err != nil {
		return false
	}
	pInfo, err := os.Stat(r.absPath)
	if err != nil {
		return false
	}
	if !os.SameFile(fInfo, pInfo) {
		return false
	}
	return filesystemRevision(fInfo) == filesystemRevision(r.before) &&
		filesystemRevision(pInfo) == filesystemRevision(r.before)
}

func (r *verifiedFileReader) Read(p []byte) (int, error) {
	if r.termErr != nil {
		return 0, r.termErr
	}
	n, err := r.file.Read(p)
	if err == io.EOF && !r.unchanged() {
		r.termErr = ErrSourceFileChangedDuringRead
		return 0, r.termErr
	}
	return n, err
}

func (r *verifiedFileReader) Close() error {
	return r.file.Close()
}
