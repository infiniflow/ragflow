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

package file

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"strings"

	"ragflow/internal/permission"
	"ragflow/internal/storage"
	"ragflow/internal/utility"
)

// maxUploadFilenameBytes is the longest name checkUploadInfoHealth accepts.
const maxUploadFilenameBytes = 255

// UploadFromURL fetches a remote URL, saves the content to the current user's
// downloads bucket, and returns the file metadata map.
//
// The remote fetch is SSRF-guarded: the scheme must be http/https and every
// address the host resolves to must be globally routable; the validated IP is pinned for the actual connection — and
// re-validated on each redirect hop — to defeat DNS-rebinding. The HTTP client
// carries connect and overall timeouts, and the response body is bounded with
// truncation detection so an oversized file is rejected rather than silently
// clipped.
func (s *FileService) UploadFromURL(ctx context.Context, rawURL string) (map[string]interface{}, error) {
	if permission.UserIDFromContext(ctx) == "" {
		return nil, permission.ErrUnauthenticated
	}
	if rawURL == "" {
		return nil, fmt.Errorf("url is required")
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return nil, fmt.Errorf("invalid or unsafe URL")
	}

	data, headers, finalURL, err := utility.FetchRemoteFileSafely(ctx, rawURL, maxRemoteFileSize)
	if err != nil {
		return nil, err
	}

	storageImpl := storage.GetStorageFactory().GetStorage()
	if storageImpl == nil {
		return nil, fmt.Errorf("storage not initialized")
	}

	contentType := headers.Get("Content-Type")
	filename := normalizeRemoteUploadFilename(finalURL, contentType, data)
	if err = s.checkUploadInfoHealth(ctx, filename); err != nil {
		return nil, err
	}
	filename, contentType, data = utility.NormalizeUploadInfoContent(filename, contentType, data)
	return s.storeUploadInfoBlob(ctx, storageImpl, filename, contentType, data)
}

func normalizeRemoteUploadFilename(rawURL, contentType string, data []byte) string {
	parsed, err := url.Parse(rawURL)
	filename := "download"
	if err == nil {
		// parsed.Path is '/'-separated on every platform, so split it with
		// path.Base: filepath.Base would apply the host OS's separator and
		// volume rules and make the stored name platform-dependent.
		filename = sanitizeFilename(path.Base(parsed.Path))
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	if ct == "application/pdf" || utility.BytesLooksLikePDF(data) {
		if !strings.HasSuffix(strings.ToLower(filename), ".pdf") {
			filename += ".pdf"
		}
	}
	// The appended ".pdf" can push a name that sanitizeFilename already
	// shortened back over the limit.
	return utility.TruncateFilename(filename, maxUploadFilenameBytes)
}

func sanitizeFilename(name string) string {
	// Split path components with path.Base, not filepath.Base: a URL path
	// segment or an upload name is sanitized identically on every GOOS, while
	// filepath.Base applies the host OS rules — on Windows it parses a leading
	// "<letter>:" as a drive volume and silently deletes it, so "a:report.pdf"
	// would lose its prefix instead of getting the ':' replaced with '_'.
	name = path.Base(name)
	// Delegate control-char stripping and forbidden-char mapping to the
	// shared component, then keep this function's ext/length/fallback policy.
	name = utility.SanitizeFileNameComponent(name)
	name = strings.Trim(name, ". ")

	if name == "" || name == "." || name == ".." {
		return "download"
	}
	if stem := strings.SplitN(strings.ToUpper(name), ".", 2)[0]; reservedDeviceNames[stem] {
		return "download"
	}
	return utility.TruncateFilename(name, maxUploadFilenameBytes)
}
