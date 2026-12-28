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

import (
	"fmt"
	"io"
	"path"
	"strings"

	"ragflow/internal/dao/localsource"
	"ragflow/internal/utility"
)

const sniffPrefixBytes = 8192

// desktopExtraTextExts are structured/config plain-text formats that RAGFlow's
// utility.FilenameType does not admit directly (.yaml is missing though .yml
// exists, and toml/log are absent). When their content sniffs as text we route
// them through the text&code parser via a .txt filename while preserving the
// original user-visible filename in DisplayName.
var desktopExtraTextExts = map[string]bool{
	".yaml": true, ".toml": true, ".log": true, ".conf": true, ".cfg": true,
	".properties": true,
}

// sniffLooksText reads up to 4-8 KiB and applies a binary-content heuristic: any
// NUL byte or >10% non-whitespace control characters means binary. High bytes
// (UTF-8, GBK, Big5 text) are never counted as control bytes so non-ASCII text
// is not misclassified as binary.
func sniffLooksText(reader io.Reader) (bool, error) {
	buf := make([]byte, sniffPrefixBytes)
	n, err := io.ReadFull(reader, buf)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return false, err
	}
	b := buf[:n]
	if len(b) == 0 {
		return true, nil
	}
	control := 0
	for _, c := range b {
		if c == 0 {
			return false, nil
		}
		if c < 0x20 && c != '\t' && c != '\n' && c != '\r' && c != '\f' {
			control++
		}
	}
	return float64(control)/float64(len(b)) < 0.1, nil
}

// classifyFilesystemAdmission fills entry admission fields for one non-ignored
// regular file. It decides:
//   - oversized / video / binary / cloud_placeholder skips (skipCode set), and
//   - text-extension routing for .yaml/.toml/.log/extensionless-text files.
//
// Known supported extensions never get opened during the scan.
func (c *FilesystemConnector) classifyFilesystemAdmission(rel string, entry *filesystemEntry) {
	name := path.Base(rel)
	ext := strings.ToLower(path.Ext(name))
	entry.extOverride = ""
	entry.displayName = ""

	if c.maxDocument > 0 && entry.size > c.maxDocument {
		entry.skipCode = localsource.ReasonOversized
		entry.skipReason = fmt.Sprintf("file is %d bytes, exceeding the %d-byte source limit", entry.size, c.maxDocument)
		return
	}

	ftype := utility.FilenameType(name)
	if utility.IsVideoExtension(ext) {
		entry.skipCode = localsource.ReasonVideo
		entry.skipReason = "video files are not supported by the parser and are excluded from local indexing"
		return
	}

	// Known supported extensions pass directly; .yaml/.toml/etc. and unknown or
	// extensionless names are sniffed so binary files never become ".txt" docs.
	extraText := desktopExtraTextExts[ext]
	if ftype == utility.FileTypeOTHER || extraText {
		f, _, _, err := c.openWithinRoot(rel)
		if err != nil {
			entry.skipCode = localsource.ReasonUnsupported
			entry.skipReason = "cannot read file for type sniffing: " + err.Error()
			return
		}
		isText, sniffErr := sniffLooksText(f)
		_ = f.Close()
		if sniffErr != nil {
			entry.skipCode = localsource.ReasonUnsupported
			entry.skipReason = "type sniff failed: " + sniffErr.Error()
			return
		}
		if !isText {
			entry.skipCode = localsource.ReasonBinary
			entry.skipReason = "binary content (no supported parser); skipped instead of being forced to .txt"
			return
		}
		if ftype == utility.FileTypeOTHER || extraText {
			// Route via text parser while DisplayName keeps the original name.
			entry.extOverride = ".txt"
			entry.displayName = name
			return
		}
	}
}
