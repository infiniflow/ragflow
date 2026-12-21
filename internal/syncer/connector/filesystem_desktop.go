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
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"ragflow/internal/blobs"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/localfs"
	"ragflow/internal/utility"
)

// SourceFilesystem is the source name the desktop build registers. It is not
// part of the deployed build: a path that exists on one host does not exist on
// the host that parses the document next.
const SourceFilesystem = "filesystem"

const (
	filesystemDefaultBatchSize       = 200
	filesystemDefaultSizeThreshold   = 32 << 20
	filesystemDefaultMaxDocumentSize = 128 << 20
	filesystemSourceTypePrefixSlash  = SourceFilesystem + "/"
)

// FilesystemConnector indexes one directory in place.
type FilesystemConnector struct {
	root          string
	rootIdentity  string
	recursive     bool
	ignore        []string
	sizeThreshold int64
	maxDocument   int64
}

// NewFilesystemConnector builds the connector from a configuration map. The
// only required key is "root"; everything else has a documented default so the
// desktop UI can create a source with one input.
func NewFilesystemConnector(config map[string]any) (*FilesystemConnector, error) {
	root := strings.TrimSpace(stringConfig(config["root"]))
	if root == "" {
		return nil, fmt.Errorf("no root folder was provided in connector settings")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve root folder %q: %w", root, err)
	}
	// WalkDir does not descend into a symlinked root, and a root symlink would
	// also let the root identity and containers disagree about the path. Store
	// and scan the target directory instead.
	if resolved, resolveErr := filepath.EvalSymlinks(abs); resolveErr == nil {
		abs = resolved
	}
	sizeThreshold := int64(configInt(config["size_threshold"], int(filesystemDefaultSizeThreshold)))
	if sizeThreshold <= 0 {
		sizeThreshold = filesystemDefaultSizeThreshold
	}
	maxDocument := int64(configInt(config["max_document_bytes"], int(filesystemDefaultMaxDocumentSize)))
	if maxDocument <= 0 {
		maxDocument = filesystemDefaultMaxDocumentSize
	}
	rootIdentity, _ := config["root_identity"].(string)
	return &FilesystemConnector{
		root:          abs,
		rootIdentity:  strings.TrimSpace(rootIdentity),
		recursive:     configBoolDefault(config["recursive"], true),
		ignore:        configStringList(config["ignore"]),
		sizeThreshold: sizeThreshold,
		maxDocument:   maxDocument,
	}, nil
}

// Validate checks that the root exists, is a directory, and is readable.
func (c *FilesystemConnector) Validate(ctx context.Context) error {
	if c == nil {
		return fmt.Errorf("filesystem connector is nil")
	}
	info, err := os.Stat(c.root)
	if err != nil {
		return fmt.Errorf("access root folder %s: %w", c.root, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("root folder %s is not a directory", c.root)
	}
	// Validation runs on an unsaved form that has no stored identity yet, so
	// here only the path's current volume must be identifiable. Runtime scans
	// use checkVolume and compare the stored identity.
	if localfs.RootIdentity(c.root) == "" {
		return fmt.Errorf("cannot identify the volume holding %s", c.root)
	}
	entries, err := os.ReadDir(c.root)
	if err != nil {
		return fmt.Errorf("read root folder %s: %w", c.root, err)
	}
	_ = entries
	return nil
}

// checkVolume refuses to work against a different disk mounted at the indexed
// path: the inode keys stored for the old volume would all miss, and the scan
// would look like "everything was deleted and replaced".
func (c *FilesystemConnector) checkVolume() error {
	current := localfs.RootIdentity(c.root)
	if current == "" {
		return fmt.Errorf("cannot identify the volume holding %s; the source cannot be scanned safely", c.root)
	}
	if c.rootIdentity == "" {
		return fmt.Errorf("the source %s has no recorded volume identity; remove and re-add the folder before scanning", c.root)
	}
	if c.rootIdentity != current {
		return fmt.Errorf("the volume at %s changed since this source was indexed (was %s, now %s); rebuild the source before scanning", c.root, c.rootIdentity, current)
	}
	return nil
}

// ValidateConnectorSetting validates an unsaved configuration.
func (c *FilesystemConnector) ValidateConnectorSetting(ctx context.Context, request map[string]any) error {
	connector, err := NewFilesystemConnector(request)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, connectorSettingValidationTimeout)
	defer cancel()
	return connector.Validate(ctx)
}

// OpenSync opens one sync session over a stable snapshot of the tree.
func (c *FilesystemConnector) OpenSync(ctx context.Context, request SyncRequest) (SyncSession, error) {
	if err := c.checkVolume(); err != nil {
		return nil, err
	}
	entries, err := c.scan(ctx)
	if err != nil {
		return nil, err
	}
	start := 0
	if request.Resume != nil {
		cursor := request.Resume.Cursor
		start = sort.Search(len(entries), func(i int) bool { return entries[i].rel > cursor })
	}
	return &filesystemSyncSession{
		connector:  c,
		entries:    entries,
		index:      start,
		importMode: request.ImportMode,
	}, nil
}

// OpenPrune opens a session that streams every source ID currently on disk.
// A scan that cannot read a directory fails instead of returning a short
// snapshot, so a prune never deletes documents because a volume was missing.
func (c *FilesystemConnector) OpenPrune(ctx context.Context, request PruneRequest) (PruneSession, error) {
	if err := c.checkVolume(); err != nil {
		return nil, err
	}
	entries, err := c.scan(ctx)
	if err != nil {
		return nil, err
	}
	return &filesystemPruneSession{entries: entries}, nil
}

// Fetch reads one file for a copy import.
func (c *FilesystemConnector) Fetch(ctx context.Context, ref FetchReference) ([]byte, error) {
	var payload filesystemFetchReference
	if err := decodeFetchReference(ref.Key, &payload); err != nil {
		return nil, err
	}
	file, info, clean, err := c.openWithinRoot(payload.Path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	if info.Size() > c.sizeThreshold {
		return nil, fmt.Errorf("%s exceeds size threshold of %d", clean, c.sizeThreshold)
	}
	data, err := io.ReadAll(io.LimitReader(file, c.sizeThreshold+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > c.sizeThreshold {
		return nil, fmt.Errorf("%s exceeds size threshold of %d", clean, c.sizeThreshold)
	}
	return data, nil
}

// filesystemFetchReference is the JSON payload a FetchReference carries.
type filesystemFetchReference struct {
	Path string `json:"path"`
}

// scan snapshots the tree. It never reads file contents: identity, size and
// mtime are enough for the runner to decide what changed.
func (c *FilesystemConnector) scan(ctx context.Context) ([]filesystemEntry, error) {
	entries := make([]filesystemEntry, 0, 256)
	err := filepath.WalkDir(c.root, func(absolute string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			// An unreadable directory must fail the scan: treating it as empty
			// would let a prune delete every document under it.
			return fmt.Errorf("walk %s: %w", absolute, walkErr)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if absolute == c.root {
			return nil
		}
		rel, err := filepath.Rel(c.root, absolute)
		if err != nil {
			return fmt.Errorf("resolve relative path for %s: %w", absolute, err)
		}
		rel = filepath.ToSlash(rel)
		if !c.recursive && strings.Contains(rel, "/") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if c.ignored(rel, entry.Name()) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			// Following symlinks can escape the root and duplicate subtrees;
			// the default is not to follow them.
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("stat %s: %w", absolute, err)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		entries = append(entries, filesystemEntry{
			rel:      rel,
			size:     info.Size(),
			modified: info.ModTime(),
			identity: filesystemIdentity(info, rel),
			revision: filesystemRevision(info),
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })
	return entries, nil
}

// ignored reports whether a path is excluded by the configured patterns.
func (c *FilesystemConnector) ignored(rel, name string) bool {
	return filesystemPathIgnored(c.ignore, rel, name)
}

// FilesystemPathIgnored reports whether a path is excluded by a filesystem
// source's ignore patterns. It is the same matcher scan uses, exported so the
// desktop watcher skips the same subtrees instead of watching ignored trees.
func FilesystemPathIgnored(ignore []string, rel, name string) bool {
	return filesystemPathIgnored(ignore, rel, name)
}

func filesystemPathIgnored(ignore []string, rel, name string) bool {
	for _, pattern := range ignore {
		if pattern == name {
			return true
		}
		if matched, err := path.Match(pattern, name); err == nil && matched {
			return true
		}
		if matched, err := path.Match(pattern, rel); err == nil && matched {
			return true
		}
	}
	return false
}

// FilesystemWatchOptions returns the traversal options stored in a filesystem
// connector config, parsed with the same defaults the scanner uses.
func FilesystemWatchOptions(config map[string]any) (bool, []string) {
	return configBoolDefault(config["recursive"], true), configStringList(config["ignore"])
}

// cleanLocator validates a source locator without rewriting it: leading or
// trailing spaces are part of the file name. Only an actually empty value is
// missing; "." and ".." and absolute or volume-qualified paths are invalid.
func (c *FilesystemConnector) cleanLocator(locator string) (string, error) {
	if locator == "" {
		return "", fmt.Errorf("invalid source locator %q", locator)
	}
	clean := path.Clean(locator)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
		return "", fmt.Errorf("invalid source locator %q", locator)
	}
	local := filepath.FromSlash(clean)
	if filepath.IsAbs(local) || filepath.VolumeName(local) != "" {
		return "", fmt.Errorf("invalid source locator %q", locator)
	}
	absolute := filepath.Join(c.root, local)
	rel, err := filepath.Rel(c.root, absolute)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("source locator %q escapes the root folder", locator)
	}
	return clean, nil
}

// absolutePath joins a source locator onto the root and refuses anything that
// escapes it lexically. The locator comes from the database, which a user can
// edit, so it is validated rather than trusted.
func (c *FilesystemConnector) absolutePath(locator string) (string, error) {
	clean, err := c.cleanLocator(locator)
	if err != nil {
		return "", err
	}
	return filepath.Join(c.root, filepath.FromSlash(clean)), nil
}

// openWithinRoot opens one locator under the root. os.Root refuses symbolic
// links and junctions that escape the directory at open time on every
// platform, which the lexical check alone cannot do when a component is
// replaced by a link after a scan.
func (c *FilesystemConnector) openWithinRoot(locator string) (*os.File, os.FileInfo, string, error) {
	clean, err := c.cleanLocator(locator)
	if err != nil {
		return nil, nil, "", err
	}
	root, err := os.OpenRoot(c.root)
	if err != nil {
		return nil, nil, clean, fmt.Errorf("open root %s: %w", c.root, err)
	}
	defer func() { _ = root.Close() }()
	file, err := root.Open(filepath.FromSlash(clean))
	if err != nil {
		return nil, nil, clean, fmt.Errorf("open %s: %w", clean, err)
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, nil, clean, fmt.Errorf("stat %s: %w", clean, err)
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		return nil, nil, clean, fmt.Errorf("%s is not a regular file", clean)
	}
	return file, info, clean, nil
}

// filesystemEntry is one regular file in the snapshot.
type filesystemEntry struct {
	rel      string
	size     int64
	modified time.Time
	identity string
	revision string
}

// filesystemSyncSession streams the snapshot in batches.
type filesystemSyncSession struct {
	connector  *FilesystemConnector
	entries    []filesystemEntry
	index      int
	importMode string
}

// NextBatch emits one batch and the checkpoint that resumes after it.
func (s *filesystemSyncSession) NextBatch(ctx context.Context) (SyncBatch, error) {
	if err := ctx.Err(); err != nil {
		return SyncBatch{}, err
	}
	if s.index >= len(s.entries) {
		return SyncBatch{}, io.EOF
	}
	end := s.index + filesystemDefaultBatchSize
	if end > len(s.entries) {
		end = len(s.entries)
	}
	batch := SyncBatch{Documents: make([]SourceDocument, 0, end-s.index)}
	var last filesystemEntry
	for _, entry := range s.entries[s.index:end] {
		batch.Documents = append(batch.Documents, s.document(entry))
		last = entry
	}
	s.index = end
	batch.Checkpoint = &SyncCheckpoint{Cursor: last.rel, SourceID: last.rel}
	return batch, nil
}

// Close releases nothing: a batch holds plain values.
func (s *filesystemSyncSession) Close() error { return nil }

// Fetch reads one file for a copy import.
func (s *filesystemSyncSession) Fetch(ctx context.Context, ref FetchReference) ([]byte, error) {
	return s.connector.Fetch(ctx, ref)
}

func (s *filesystemSyncSession) document(entry filesystemEntry) SourceDocument {
	name := path.Base(entry.rel)
	document := SourceDocument{
		SourceID: entry.identity,
		// The display name is the file's own name: the directory is carried by
		// Locator and shown as its own column. Rendering "a / b/report.md" as a
		// file name is what confuses users.
		SemanticIdentifier: name,
		Extension:          strings.ToLower(path.Ext(name)),
		Locator:            entry.rel,
		SizeBytes:          entry.size,
		UpdatedAt:          entry.modified,
		Fingerprint:        entry.revision,
	}
	if document.Extension == "" {
		document.Extension = ".txt"
	}
	if s.importMode != "reference" {
		document.FetchRef = &FetchReference{
			Key:      mustJSON(filesystemFetchReference{Path: entry.rel}),
			SizeHint: entry.size,
		}
	}
	return document
}

// filesystemPruneSession streams every source ID in the snapshot.
type filesystemPruneSession struct {
	entries []filesystemEntry
	index   int
}

// NextBatch emits one prune batch.
func (s *filesystemPruneSession) NextBatch(ctx context.Context) (PruneBatch, error) {
	if err := ctx.Err(); err != nil {
		return PruneBatch{}, err
	}
	if s.index >= len(s.entries) {
		return PruneBatch{}, io.EOF
	}
	end := s.index + filesystemDefaultBatchSize
	if end > len(s.entries) {
		end = len(s.entries)
	}
	batch := PruneBatch{Documents: make([]SlimDocument, 0, end-s.index)}
	for _, entry := range s.entries[s.index:end] {
		batch.Documents = append(batch.Documents, SlimDocument{SourceID: entry.identity})
	}
	s.index = end
	return batch, nil
}

// Close releases nothing.
func (s *filesystemPruneSession) Close() error { return nil }

// filesystemReader resolves documents of this source family back to disk. It is
// registered with the blob layer so parsing, previewing and downloading a
// zero-copy document all read the file in place.
type filesystemReader struct{}

// OpenLocator opens the file a document locator points at.
func (filesystemReader) OpenLocator(ctx context.Context, sourceType, locator string) (io.ReadCloser, int64, error) {
	connector, err := loadFilesystemConnector(ctx, sourceType)
	if err != nil {
		return nil, 0, err
	}
	if err := connector.checkVolume(); err != nil {
		return nil, 0, err
	}
	file, info, clean, err := connector.openWithinRoot(locator)
	if err != nil {
		return nil, 0, err
	}
	if connector.maxDocument > 0 && info.Size() > connector.maxDocument {
		_ = file.Close()
		return nil, 0, fmt.Errorf("%s is %d bytes, which exceeds the %d-byte limit for this source", clean, info.Size(), connector.maxDocument)
	}
	return file, info.Size(), nil
}

// loadFilesystemConnector rebuilds a connector from its stored configuration.
// sourceType is "<source>/<connectorID>".
func loadFilesystemConnector(ctx context.Context, sourceType string) (*FilesystemConnector, error) {
	if !strings.HasPrefix(strings.ToLower(sourceType), filesystemSourceTypePrefixSlash) {
		return nil, fmt.Errorf("source %q is not a local folder", sourceType)
	}
	connectorID := sourceType[len(filesystemSourceTypePrefixSlash):]
	record, err := dao.NewConnectorDAO().GetByID(ctx, dao.DB, connectorID)
	if err != nil {
		return nil, fmt.Errorf("load local folder source %s: %w", connectorID, err)
	}
	config, err := common.DecryptConnectorCredentials(record.Config)
	if err != nil {
		return nil, err
	}
	// The connector column is the single source of the volume identity;
	// config is user-editable form data and carries no duplicate copy.
	config["root_identity"] = record.RootIdentity
	return NewFilesystemConnector(config)
}

// mustJSON renders a fetch reference for the session to read back.
func mustJSON(value any) string { return utility.MustJSON(value) }

// decodeFetchReference unmarshals a fetch reference key.
func decodeFetchReference(key string, target any) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("fetch reference is empty")
	}
	return json.Unmarshal([]byte(key), target)
}

// configStringList reads a string list from either a JSON array or a
// comma-separated string, which is how the desktop form submits patterns.
func configStringList(value any) []string {
	switch typed := value.(type) {
	case nil:
		return nil
	case string:
		parts := strings.Split(typed, ",")
		result := make([]string, 0, len(parts))
		for _, part := range parts {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				result = append(result, trimmed)
			}
		}
		return result
	case []string:
		return typed
	case []any:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			if trimmed := strings.TrimSpace(fmt.Sprint(item)); trimmed != "" {
				result = append(result, trimmed)
			}
		}
		return result
	default:
		return nil
	}
}

var _ blobs.Resolver = filesystemReader{}
