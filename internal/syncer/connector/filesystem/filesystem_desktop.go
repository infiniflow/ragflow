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
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	syncerconnector "ragflow/internal/syncer/connector"
	"sort"
	"strings"
	"time"

	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/dao/localsource"
	"ragflow/internal/storage"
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

// ErrSourceFileChangedDuringRead is returned by the verified locator reader
// when a file changed (or was replaced at its path) while its bytes were being
// read. Returning the error instead of the bytes prevents indexing a torn mix
// of two revisions.
var ErrSourceFileChangedDuringRead = errors.New("source file changed while being read")

// FilesystemConnector indexes one directory in place.
type FilesystemConnector struct {
	root          string
	rootIdentity  string
	recursive     bool
	ignore        []string
	ignoreMatcher *FilesystemIgnore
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
	recursive, ignore, respectGitignore, allowHidden := SourceRules(config)
	return &FilesystemConnector{
		root:          abs,
		rootIdentity:  strings.TrimSpace(rootIdentity),
		recursive:     recursive,
		ignore:        ignore,
		ignoreMatcher: CompileFilesystemIgnore(ignore, respectGitignore, allowHidden, abs),
		sizeThreshold: sizeThreshold,
		maxDocument:   maxDocument,
	}, nil
}

// FilesystemIgnoreList resolves the configured ignore patterns with defaults.
func FilesystemIgnoreList(config map[string]any) []string {
	ignore := configStringList(config["ignore"])
	if len(ignore) == 0 {
		return DefaultFilesystemIgnore()
	}
	return ignore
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
	if RootIdentity(c.root) == "" {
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
// path.
func (c *FilesystemConnector) checkVolume() error {
	current := RootIdentity(c.root)
	if current == "" {
		return fmt.Errorf("cannot identify the volume holding %s; the source cannot be scanned safely", c.root)
	}
	if c.rootIdentity == "" {
		return fmt.Errorf("the source %s has no recorded volume identity; rebuild the folder source before scanning", c.root)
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
func (c *FilesystemConnector) OpenSync(ctx context.Context, request syncerconnector.SyncRequest) (syncerconnector.SyncSession, error) {
	if err := c.checkVolume(); err != nil {
		return nil, err
	}
	entries, err := c.scan(ctx, request.ConnectorID)
	if err != nil {
		return nil, err
	}
	recordFilesystemSnapshot(request.ConnectorID, c.root, entries)

	// Emit only admitted files; skipped entries (binary, video, oversized,
	// cloud placeholders) are tracked in the skip ledger instead of entering
	// SyncRunner batches and failing there repeatedly.
	emitted := make([]filesystemEntry, 0, len(entries))
	var totalBytes int64
	for _, entry := range entries {
		if !entry.isEmitted() {
			continue
		}
		emitted = append(emitted, entry)
		totalBytes += entry.size
	}
	// Always enumerate from the start of the sorted snapshot. The scan above has
	// already walked every file, so skipping ahead to a checkpoint cursor saves
	// almost nothing — and a retry after a mid-run failure would otherwise miss
	// files created behind the cursor until the next full sync cycle. Unchanged
	// documents are cheaply skipped by the sink's fingerprint check.
	return &filesystemSyncSession{
		connector:  c,
		emitted:    emitted,
		index:      0,
		totalBytes: totalBytes,
		importMode: request.ImportMode,
	}, nil
}

// OpenPrune opens a session that streams every non-ignored SourceID currently
// on disk — including files currently skipped by admission (oversized, binary,
// video, cloud placeholder) so a file still on disk never has its previously
// indexed document pruned. A directory read error fails the scan instead of
// returning a short snapshot.
func (c *FilesystemConnector) OpenPrune(ctx context.Context, request syncerconnector.PruneRequest) (syncerconnector.PruneSession, error) {
	if err := c.checkVolume(); err != nil {
		return nil, err
	}
	entries, err := c.scan(ctx, request.ConnectorID)
	if err != nil {
		return nil, err
	}
	recordFilesystemSnapshot(request.ConnectorID, c.root, entries)
	return &filesystemPruneSession{entries: entries}, nil
}

// Fetch reads one file for a copy import, with torn-read verification.
func (c *FilesystemConnector) Fetch(ctx context.Context, ref syncerconnector.FetchReference) ([]byte, error) {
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
	absPath, err := c.absolutePath(payload.Path)
	if err != nil {
		return nil, err
	}
	vr := newVerifiedFileReader(file, absPath, info)
	data, err := io.ReadAll(io.LimitReader(vr, c.sizeThreshold+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > c.sizeThreshold {
		return nil, fmt.Errorf("%s exceeds size threshold of %d", clean, c.sizeThreshold)
	}
	return data, nil
}

type filesystemFetchReference struct {
	Path string `json:"path"`
}

// scan snapshots the tree with gitignore-aware pruning and computes content
// hashes through the Carry cache (double-condition cached: no dirty event for
// the file/its ancestors AND identical size/mtime/identity fingerprint).
func (c *FilesystemConnector) scan(ctx context.Context, connectorID string) ([]filesystemEntry, error) {
	entries := make([]filesystemEntry, 0, 256)
	seenRels := make(map[string]bool, 256)
	var skips []localsource.SkipEntry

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
		if !c.recursive && entry.IsDir() {
			// Non-recursive sources still index regular files directly under
			// the root; only subdirectories are not descended into.
			return fs.SkipDir
		}
		if isInternalDataDirRel(c.root, rel) {
			// Never scan or hash our own data directory even when nested under
			// a source root (prevents self-indexing metadata.db and blobs).
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if ignored, _ := c.ignoreMatcher.Ignored(rel, entry.Name(), entry.IsDir()); ignored {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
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
			// A file deleted between enumeration and stat is skipped without
			// failing the whole run. A momentarily locked file (e.g. Windows
			// sharing violation) also skips this round WITHOUT aborting the
			// walk; keep it in entries/seenRels so prune still retains its
			// previously indexed document.
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if isTransientSourceFileLockErr(err) {
				seenRels[rel] = true
				entries = append(entries, filesystemEntry{
					rel: rel, identity: "path:" + rel, transientSkip: true,
				})
				return nil
			}
			return fmt.Errorf("stat %s: %w", absolute, err)
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		seenRels[rel] = true

		e := filesystemEntry{
			rel:      rel,
			size:     info.Size(),
			modified: info.ModTime(),
			identity: filesystemIdentity(info, rel),
			revision: filesystemRevision(info),
		}
		if filesystemIsDataless(info) {
			e.skipCode = localsource.ReasonCloudPlaceholder
			e.skipReason = "cloud placeholder not downloaded locally; download it to index its content"
		} else {
			c.classifyFilesystemAdmission(rel, &e)
			if e.skipCode == "" {
				digest, ok := carryStore.digestFor(c.root, rel, absolute, info)
				if !ok {
					// Changed mid-hash or unreadable right now: skip emitting this
					// round without marking it permanently unsupported; its old
					// document (if any) is retained because rel is in seenRels.
					e.transientSkip = true
				} else {
					e.contentHash = digest
				}
			}
		}
		if e.skipCode != "" {
			skips = append(skips, localsource.SkipEntry{
				ConnectorID: connectorID,
				Rel:         rel,
				ReasonCode:  e.skipCode,
				Reason:      e.skipReason,
				Revision:    e.revision,
				Size:        e.size,
			})
		}
		entries = append(entries, e)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })
	pruneCarryRoot(c.root, seenRels)

	if connectorID != "" && dao.DB != nil {
		if changed, err := localsource.SyncScanSkips(ctx, dao.DB, connectorID, skips, seenRels); err != nil {
			common.Warn("local source: persist skip ledger failed: " + err.Error())
		} else if changed > 0 {
			common.Info(fmt.Sprintf("local source: %d files skipped (%d new or changed) in %s", len(skips), changed, c.root))
		}
	}
	return entries, nil
}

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

func (c *FilesystemConnector) absolutePath(locator string) (string, error) {
	clean, err := c.cleanLocator(locator)
	if err != nil {
		return "", err
	}
	return filepath.Join(c.root, filepath.FromSlash(clean)), nil
}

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

type filesystemEntry struct {
	rel           string
	size          int64
	modified      time.Time
	identity      string
	revision      string
	contentHash   string
	skipCode      string
	skipReason    string
	transientSkip bool
	extOverride   string
	displayName   string
}

func (e filesystemEntry) isEmitted() bool {
	return e.skipCode == "" && !e.transientSkip
}

type filesystemSyncSession struct {
	connector  *FilesystemConnector
	emitted    []filesystemEntry
	index      int
	totalBytes int64
	importMode string
}

// ProgressTotals reports the item and byte denominators of the files this
// session will actually emit, for byte-weighted progress/ETA tracking.
func (s *filesystemSyncSession) ProgressTotals() (items int, bytes int64) {
	return len(s.emitted) - s.index, s.remainingBytes()
}

func (s *filesystemSyncSession) remainingBytes() int64 {
	var sum int64
	for _, e := range s.emitted[s.index:] {
		sum += e.size
	}
	return sum
}

func (s *filesystemSyncSession) NextBatch(ctx context.Context) (syncerconnector.SyncBatch, error) {
	if err := ctx.Err(); err != nil {
		return syncerconnector.SyncBatch{}, err
	}
	if s.index >= len(s.emitted) {
		return syncerconnector.SyncBatch{}, io.EOF
	}
	end := s.index + filesystemDefaultBatchSize
	if end > len(s.emitted) {
		end = len(s.emitted)
	}
	batch := syncerconnector.SyncBatch{Documents: make([]syncerconnector.SourceDocument, 0, end-s.index)}
	var last filesystemEntry
	for _, entry := range s.emitted[s.index:end] {
		batch.Documents = append(batch.Documents, s.document(entry))
		last = entry
	}
	s.index = end
	batch.Checkpoint = &syncerconnector.SyncCheckpoint{Cursor: last.rel, SourceID: last.rel}
	return batch, nil
}

func (s *filesystemSyncSession) Close() error { return nil }

func (s *filesystemSyncSession) Fetch(ctx context.Context, ref syncerconnector.FetchReference) ([]byte, error) {
	return s.connector.Fetch(ctx, ref)
}

func (s *filesystemSyncSession) document(entry filesystemEntry) syncerconnector.SourceDocument {
	name := path.Base(entry.rel)
	ext := strings.ToLower(path.Ext(name))
	if entry.extOverride != "" {
		ext = entry.extOverride
	}
	document := syncerconnector.SourceDocument{
		SourceID: entry.identity,
		// The display name is the file's own name; directories live in Locator
		// and DisplayName carries the exact original name when Extension was
		// normalized for parser routing (e.g. .yaml -> .txt).
		SemanticIdentifier: name,
		DisplayName:        entry.displayName,
		Extension:          ext,
		Locator:            entry.rel,
		SizeBytes:          entry.size,
		UpdatedAt:          entry.modified,
		// Fingerprint is the real content hash (not mtime:size), so touching a
		// file without changing bytes never triggers a re-parse, and content_hash
		// keeps its meaning per the zero-copy design.
		Fingerprint: entry.contentHash,
	}
	if document.Extension == "" || document.Extension == "." {
		document.Extension = ".txt"
	}
	if s.importMode != "reference" {
		document.FetchRef = &syncerconnector.FetchReference{
			Key:      mustJSON(filesystemFetchReference{Path: entry.rel}),
			SizeHint: entry.size,
		}
	}
	return document
}

type filesystemPruneSession struct {
	entries []filesystemEntry
	index   int
}

func (s *filesystemPruneSession) NextBatch(ctx context.Context) (syncerconnector.PruneBatch, error) {
	if err := ctx.Err(); err != nil {
		return syncerconnector.PruneBatch{}, err
	}
	if s.index >= len(s.entries) {
		return syncerconnector.PruneBatch{}, io.EOF
	}
	end := s.index + filesystemDefaultBatchSize
	if end > len(s.entries) {
		end = len(s.entries)
	}
	batch := syncerconnector.PruneBatch{Documents: make([]syncerconnector.SlimDocument, 0, end-s.index)}
	for _, entry := range s.entries[s.index:end] {
		batch.Documents = append(batch.Documents, syncerconnector.SlimDocument{SourceID: entry.identity})
	}
	s.index = end
	return batch, nil
}

func (s *filesystemPruneSession) Close() error { return nil }

type filesystemReader struct{}

func (filesystemReader) OpenLocator(ctx context.Context, sourceType, locator string) (io.ReadCloser, int64, error) {
	connector, err := loadFilesystemConnectorCached(ctx, sourceType)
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
	absPath, err := connector.absolutePath(clean)
	if err != nil {
		_ = file.Close()
		return nil, 0, err
	}
	return newVerifiedFileReader(file, absPath, info), info.Size(), nil
}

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
	config["root_identity"] = record.RootIdentity
	return NewFilesystemConnector(config)
}

func mustJSON(value any) string { return utility.MustJSON(value) }

func decodeFetchReference(key string, target any) error {
	if strings.TrimSpace(key) == "" {
		return fmt.Errorf("fetch reference is empty")
	}
	return json.Unmarshal([]byte(key), target)
}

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

var _ storage.Resolver = filesystemReader{}
