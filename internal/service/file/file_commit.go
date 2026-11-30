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
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"ragflow/internal/common"
	"ragflow/internal/dao"
	"ragflow/internal/engine"
	enginetypes "ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/permission"
	"ragflow/internal/storage"
	"ragflow/internal/utility"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// FileCommitService file commit service
type FileCommitService struct {
	commitDAO     *dao.FileCommitDAO
	commitItemDAO *dao.FileCommitItemDAO
	fileDAO       *dao.FileDAO
	kbDAO         *dao.KnowledgebaseDAO
}

// NewFileCommitService create file commit service
func NewFileCommitService() *FileCommitService {
	return &FileCommitService{
		commitDAO:     dao.NewFileCommitDAO(),
		commitItemDAO: dao.NewFileCommitItemDAO(),
		fileDAO:       dao.NewFileDAO(),
		kbDAO:         dao.NewKnowledgebaseDAO(),
	}
}

// maxCommitFolderDepth bounds the ancestor walk that places a commit's file IDs
// inside the commit folder. Folder chains are short; the bound only stops a
// corrupted parent_id cycle.
const maxCommitFolderDepth = 64

// ErrDeleteLiveFile rejects a delete change for a file that still exists in the
// commit folder. Recording the tombstone would hide the live file from
// GetUncommittedChanges, which skips every committed tombstone and marks the
// entry as processed, so later edits would never be reported.
var ErrDeleteLiveFile = errors.New("cannot commit the deletion of a file that is still in the folder")

// ErrInvalidRenameTarget rejects a rename change whose target is empty or
// exceeds the stored name limit. The handler maps it to a client error instead
// of a server fault.
var ErrInvalidRenameTarget = errors.New("invalid file rename target")

// fileTreeContains reports whether fileID, or one of its ancestors, is folderID.
// It walks from the file upwards rather than scanning the folder, and treats an
// unknown ID as outside: a deletion is only valid for a file that is already
// gone. The seen set stops a corrupted parent_id cycle.
func (s *FileCommitService) fileTreeContains(ctx context.Context, tx *gorm.DB, folderID, fileID string) (bool, error) {
	seen := make(map[string]bool)
	current := fileID
	for current != "" && !seen[current] {
		seen[current] = true
		if current == folderID {
			return true, nil
		}
		var file entity.File
		err := tx.WithContext(ctx).Select("id", "parent_id").Where("id = ?", current).First(&file).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("resolve file %s: %w", fileID, err)
		}
		current = file.ParentID
	}
	return false, nil
}

// normalizeCommitRenames trims and validates every rename target before the
// transaction writes objects or rows. Object storage has no transaction, so a
// later invalid rename would otherwise leave objects written by earlier
// add/modify changes behind.
func normalizeCommitRenames(changes []entity.FileChange) ([]entity.FileChange, error) {
	normalized := make([]entity.FileChange, len(changes))
	copy(normalized, changes)
	for i := range normalized {
		if normalized[i].Operation != "rename" {
			continue
		}
		normalized[i].NewName = strings.TrimSpace(normalized[i].NewName)
		if err := common.ValidateNameRunes(normalized[i].NewName, common.NameLimit255); err != nil {
			return nil, fmt.Errorf("%w for file %s: %v", ErrInvalidRenameTarget, normalized[i].FileID, err)
		}
	}
	return normalized, nil
}

// CreateCommit creates a new commit for a workspace folder through the
// caller-supplied db handle. Pass dao.DB for a standalone write, or a
// transaction handle to join a larger unit of work; a nil db falls back to
// dao.DB. Both the read of the latest commit and
// all writes use the same handle, so a caller's uncommitted rows are visible.
// Object storage writes stay inside the transaction (best-effort on failure).
func (s *FileCommitService) CreateCommit(ctx context.Context, db *gorm.DB, folderID, authorID, message string, changes []entity.FileChange) (*entity.FileCommit, error) {
	if db == nil {
		db = dao.DB
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return nil, errors.New("commit message is required")
	}
	if utf8.RuneCountInString(message) > 512 {
		return nil, errors.New("commit message must be at most 512 characters")
	}
	normalizedChanges, err := normalizeCommitRenames(changes)
	if err != nil {
		return nil, err
	}
	changes = normalizedChanges
	// 1. Get the latest commit for this folder
	latestCommit, _ := s.commitDAO.GetLatestByFolderID(ctx, db, folderID)

	// 2. Build tree state from latest commit
	treeState := make(map[string]interface{})
	if latestCommit != nil && latestCommit.TreeState != nil {
		if err := json.Unmarshal([]byte(*latestCommit.TreeState), &treeState); err != nil {
			common.Warn("failed to unmarshal previous tree state", zap.Error(err))
			treeState = make(map[string]interface{})
		}
	}

	// 3. Create commit record
	commitID := common.GenerateUUID()
	nowMs := time.Now().UnixMilli()

	commit := &entity.FileCommit{
		ID:        commitID,
		FolderID:  folderID,
		Message:   message,
		AuthorID:  authorID,
		FileCount: len(changes),
	}

	if latestCommit != nil {
		parentID := latestCommit.ID
		commit.ParentID = &parentID
	}

	// All DB operations run inside a single transaction.
	var treeStr string
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Authorize the named files against the rows this transaction is about
		// to write, holding them so a concurrent move cannot relocate a file
		// between the ancestry check and the update below.
		if err := s.authorizeCommitFiles(ctx, tx, folderID, changes, treeState); err != nil {
			return err
		}

		// Save commit
		if err := tx.Create(commit).Error; err != nil {
			return fmt.Errorf("failed to create commit: %w", err)
		}

		// Backfill parent_id for existing tree_state entries
		for fid, entry := range treeState {
			if m, ok := entry.(map[string]interface{}); ok {
				if _, has := m["parent_id"]; !has {
					var fileRec entity.File
					if err := tx.Select("parent_id").Where("id = ?", fid).First(&fileRec).Error; err == nil {
						m["parent_id"] = fileRec.ParentID
					}
				}
			}
		}

		storageImpl := storage.GetStorageFactory().GetStorage()

		for _, change := range changes {
			item := &entity.FileCommitItem{
				ID:        common.GenerateUUID(),
				CommitID:  commitID,
				FileID:    change.FileID,
				Operation: change.Operation,
			}

			switch change.Operation {
			case "add", "modify":
				contentBytes := []byte(change.Content)
				hash := sha256.Sum256(contentBytes)
				hashHex := hex.EncodeToString(hash[:])
				objKey := ".objects/" + hashHex

				if storageImpl != nil {
					if err := storageImpl.Put(ctx, folderID, objKey, contentBytes); err != nil {
						return fmt.Errorf("failed to store object: %w", err)
					}
				}

				if change.Operation == "modify" {
					if oldEntry, ok := treeState[change.FileID]; ok {
						if oldMap, ok := oldEntry.(map[string]interface{}); ok {
							if oldHash, ok := oldMap["hash"].(string); ok {
								item.OldHash = &oldHash
							}
							if oldLoc, ok := oldMap["location"].(string); ok {
								item.OldLocation = &oldLoc
							}
						}
					}
				}

				item.NewHash = &hashHex
				item.NewLocation = &objKey

				fSize := int64(len(contentBytes))
				if err := tx.Model(&entity.File{}).Where("id = ?", change.FileID).Updates(map[string]interface{}{
					"location": objKey,
					"size":     fSize,
				}).Error; err != nil {
					return fmt.Errorf("failed to update file record: %w", err)
				}

				// Look up parent_id from the File table
				fileParentID := ""
				var fileRec entity.File
				if err := tx.Select("parent_id").Where("id = ?", change.FileID).First(&fileRec).Error; err == nil {
					fileParentID = fileRec.ParentID
				}

				treeState[change.FileID] = map[string]interface{}{
					"hash":      hashHex,
					"location":  objKey,
					"name":      change.FileName,
					"size":      fSize,
					"status":    "1",
					"parent_id": fileParentID,
				}

			case "delete":
				if oldEntry, ok := treeState[change.FileID]; ok {
					if oldMap, ok := oldEntry.(map[string]interface{}); ok {
						if oldHash, ok := oldMap["hash"].(string); ok {
							item.OldHash = &oldHash
						}
						if oldLoc, ok := oldMap["location"].(string); ok {
							item.OldLocation = &oldLoc
						}
					}
				}

				// The file table has no status column: a deleted file is one
				// already removed from the live tree, so the commit only keeps
				// the tombstone in tree_state for history and diffs. A file
				// that is still live would otherwise be hidden from
				// GetUncommittedChanges for good: that scan marks every
				// committed entry as processed and skips tombstones, so the
				// live row is reported as neither deleted nor added.
				liveInFolder, err := s.fileTreeContains(ctx, tx, folderID, change.FileID)
				if err != nil {
					return err
				}
				if liveInFolder {
					return fmt.Errorf("%w: %s", ErrDeleteLiveFile, change.FileID)
				}

				if entry, ok := treeState[change.FileID]; ok {
					if entryMap, ok := entry.(map[string]interface{}); ok {
						entryMap["status"] = "0"
					}
				}

			case "rename":
				newName := change.NewName
				item.OldName = &change.OldName
				item.NewName = &newName

				if err := tx.Model(&entity.File{}).Where("id = ?", change.FileID).Update("name", newName).Error; err != nil {
					return fmt.Errorf("failed to rename file: %w", err)
				}

				if entry, ok := treeState[change.FileID]; ok {
					if entryMap, ok := entry.(map[string]interface{}); ok {
						entryMap["name"] = newName
					}
				} else {
					treeState[change.FileID] = map[string]interface{}{
						"name":   newName,
						"status": "1",
					}
				}
			}

			// Save commit item
			if err := tx.Create(item).Error; err != nil {
				return fmt.Errorf("failed to create commit item: %w", err)
			}
		}

		// Serialize and save tree state
		treeJSON, err := json.Marshal(treeState)
		if err != nil {
			return fmt.Errorf("failed to marshal tree state: %w", err)
		}
		if err = tx.Model(&entity.FileCommit{}).Where("id = ?", commitID).Update("tree_state", string(treeJSON)).Error; err != nil {
			return fmt.Errorf("failed to update tree state: %w", err)
		}
		treeStr = string(treeJSON)

		return nil
	}); err != nil {
		return nil, err
	}

	commit.TreeState = &treeStr
	commit.CreateTime = &nowMs

	return commit, nil
}

// authorizeCommitFiles rejects commit changes whose file IDs fall outside the
// commit folder. The route only proves the caller may use folderID, while every
// files[].file_id is independent client input and the writes below address file
// rows by ID alone, so an unchecked ID retargets another workspace or tenant
// (IDOR, CWE-639). A change may record the deletion of a file that was already
// removed or moved away, so such a delete-only ID is validated against the
// previous tree state instead of the file table: every ID that ever entered the
// folder history has a tree entry, and one that does not would mint a tombstone
// for an arbitrary ID that the global per-file version history then exposes.
//
// It runs inside the commit transaction and locks the rows it reads: a
// concurrent move would otherwise be able to relocate a file (or one of its
// ancestors) after the parent chain was checked and before the write.
func (s *FileCommitService) authorizeCommitFiles(ctx context.Context, tx *gorm.DB, folderID string, changes []entity.FileChange, treeState map[string]interface{}) error {
	userID := permission.UserIDFromContext(ctx)
	tenantID := permission.TenantIDFromContext(ctx)
	if tenantID == "" {
		tenantID = userID
	}
	if userID == "" {
		return permission.ErrUnauthenticated
	}
	var folder entity.File
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", folderID).First(&folder).Error; err != nil {
		return fmt.Errorf("resolve commit folder %s: %w", folderID, err)
	}
	if folder.Type != FileTypeFolder {
		return fmt.Errorf("%w: %s is not a folder", permission.ErrResourceNotFound, folderID)
	}
	if folder.TenantID != tenantID || FileOwnerUserID(&folder, userID, tenantID) != userID {
		return permission.ErrPermissionDenied
	}

	operations := make(map[string][]string, len(changes))
	ids := make([]string, 0, len(changes))
	for _, change := range changes {
		if change.FileID == "" {
			return fmt.Errorf("%w: file_id is required", permission.ErrResourceNotFound)
		}
		if _, seen := operations[change.FileID]; !seen {
			ids = append(ids, change.FileID)
		}
		operations[change.FileID] = append(operations[change.FileID], change.Operation)
	}

	files, err := lockedCommitFiles(tx, ids)
	if err != nil {
		return fmt.Errorf("resolve commit files: %w", err)
	}
	existing := make(map[string]*entity.File, len(files))
	for _, file := range files {
		existing[file.ID] = file
	}
	scoped := make(map[string]*entity.File, len(existing))
	for _, id := range ids {
		hasNonDelete := false
		for _, operation := range operations[id] {
			if operation != "delete" {
				hasNonDelete = true
				break
			}
		}
		if hasNonDelete {
			file, ok := existing[id]
			if !ok {
				return fmt.Errorf("%w: file %s not found in folder %s", permission.ErrPermissionDenied, id, folderID)
			}
			if file.TenantID != tenantID || FileOwnerUserID(file, userID, tenantID) != userID {
				return permission.ErrPermissionDenied
			}
			scoped[id] = file
		} else {
			// A delete-only change records a tombstone in tree_state and never
			// writes the file row, so the ID must be one this folder actually
			// committed before (a file since removed or moved away). An ID
			// absent from the previous tree never belonged to this history,
			// whether it still has a live row elsewhere or not.
			if _, ok := treeState[id]; !ok {
				return fmt.Errorf("%w: file %s not found in folder %s", permission.ErrPermissionDenied, id, folderID)
			}
		}
	}
	return ensureFilesInFolder(tx, folderID, scoped)
}

// lockedCommitFiles loads file rows for the commit transaction with write locks
// so their parent_id cannot change underneath the ancestry check.
func lockedCommitFiles(tx *gorm.DB, ids []string) ([]*entity.File, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var files []*entity.File
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id IN ?", ids).Find(&files).Error
	return files, err
}

// ensureFilesInFolder rejects files whose parent chain does not reach folderID.
// Ancestors are resolved one folder level at a time, so a commit verifies all of
// its files with one query per tree depth instead of one query per file.
func ensureFilesInFolder(tx *gorm.DB, folderID string, files map[string]*entity.File) error {
	if len(files) == 0 {
		return nil
	}
	parentOf := make(map[string]string, len(files))
	frontier := make([]string, 0, len(files))
	for id, file := range files {
		if id == folderID {
			continue
		}
		parentOf[id] = file.ParentID
		frontier = append(frontier, file.ParentID)
	}

	for depth := 0; depth < maxCommitFolderDepth && len(frontier) > 0; depth++ {
		load := make([]string, 0, len(frontier))
		queued := make(map[string]struct{}, len(frontier))
		for _, id := range frontier {
			if id == "" || id == folderID {
				continue
			}
			if _, known := parentOf[id]; known {
				continue
			}
			if _, dup := queued[id]; dup {
				continue
			}
			queued[id] = struct{}{}
			load = append(load, id)
		}
		if len(load) == 0 {
			break
		}
		ancestors, err := lockedCommitFiles(tx, load)
		if err != nil {
			return fmt.Errorf("resolve commit file ancestors: %w", err)
		}
		for _, ancestor := range ancestors {
			parentOf[ancestor.ID] = ancestor.ParentID
		}
		frontier = frontier[:0]
		for _, id := range load {
			parent, ok := parentOf[id]
			if !ok {
				// A missing ancestor terminates the chain for its descendants.
				parentOf[id] = ""
			}
			frontier = append(frontier, parent)
		}
	}

	for id := range files {
		if !commitFileInFolder(id, folderID, parentOf) {
			return fmt.Errorf("%w: file %s is outside folder %s", permission.ErrPermissionDenied, id, folderID)
		}
	}
	return nil
}

func commitFileInFolder(fileID, folderID string, parentOf map[string]string) bool {
	visited := make(map[string]struct{})
	for current := fileID; current != ""; {
		if current == folderID {
			return true
		}
		if _, cycle := visited[current]; cycle {
			return false
		}
		visited[current] = struct{}{}
		current = parentOf[current]
	}
	return false
}

// PageEditCommitInput carries the data needed to record a single wiki/skill
// page edit as an audit commit.
type PageEditCommitInput struct {
	DatasetID  string // knowledgebase scope, stored on the commit for isolation
	Slug       string
	PageType   string
	Title      string
	Comments   string // version note typed by the user in the commit dialog
	AuthorID   string
	OldContent string
	NewContent string
	// Page is the whole page as the engine holds it - content, title, summary,
	// topic, entities, links, source ids. It is what the snapshot stores, because
	// a restore has to put the page back whole: the body alone leaves the page's
	// summary and links describing a version that no longer exists.
	//
	// A caller that has no whole page (an edit that only knows the body) leaves it
	// nil and the snapshot falls back to the body, exactly as the history stored
	// pages before it carried whole documents.
	Page map[string]any
	// CreateTime pins the entry's timestamp instead of taking the database clock.
	// A restore uses it to land its entries no later than the version row that
	// closes the restore: a later stamp would sit outside the very version the
	// entries describe, and restoring that version would then read the state they
	// replaced.
	CreateTime *int64
	// PageChanged says the whole page moved even when the body did not. A page
	// carries more than its text - title, summary, topic, links - and an edit that
	// only moves those is still an edit: the engine holds a different page
	// afterwards.
	//
	// Without it such an edit records no version, because the body diff is what the
	// no-op test looks at and an unchanged body reads as "nothing happened". That
	// stays right for a body-only caller, whose only evidence is the body; a caller
	// that compared the whole page (a restore, which reads the engine row first)
	// knows better and says so here. The entry then stores an empty diff: the text
	// did not move, and a renderer showing nothing is the honest answer.
	PageChanged bool
}

// pageSnapshot is the object a page commit stores: the whole page, plus the
// format version that says how to read it.
//
// The version is what keeps old objects readable. Before this existed the object
// was the page body itself, so a decoder that finds no format field treats the
// bytes as content rather than failing - the history is append-only and its older
// half cannot be rewritten.
type pageSnapshot struct {
	Format int            `json:"format"`
	Page   map[string]any `json:"page"`
}

// pageSnapshotFormat is the version this build writes.
const pageSnapshotFormat = 1

// wikiFileID derives the stable file key used to scope page-edit commits to a
// specific knowledgebase and page, so identical slugs in different
// knowledgebases never share a commit parent or history.
func wikiFileID(datasetID, pageType, slug string) string {
	return datasetID + "/" + pageType + "/" + slug
}

var pageCommitSeq atomic.Uint64

const (
	wikiContentStorage     = "minio"
	wikiCommitBucketPrefix = ".wiki_commits"
)

// RecordPageEdit records a wiki/skill page edit as an audit commit with a
// git-style parent chain (each edit points at the previous commit for the same
// page). The post-save content is stored as a content-addressed object and a
// unified diff is stored on the commit item. The commit is scoped to the
// dataset via FolderID and a derived page file key so page histories never cross
// knowledgebase boundaries.
//
// This path is independent of the workspace File tree (it does not require a
// File record or a tree_state snapshot). The db handle is caller-supplied: pass
// dao.DB for a standalone write, or nil to fall back to dao.DB. The parent
// lookup and the database clock read use the same handle as the write. The page
// snapshot is stored best-effort before the transaction, as before.
//
// A caller-owned transaction handle is accepted only when the transaction is
// wrapped in WithPageCommitLock, which holds the per-page lock until the caller
// commits or rolls back. Without that wrapper the lock would end before the
// caller's commit and a concurrent edit could fork the parent chain, so it is
// rejected. Standalone callers need no wrapper.
func (s *FileCommitService) RecordPageEdit(ctx context.Context, db *gorm.DB, in PageEditCommitInput) (*entity.FileCommit, error) {
	if db == nil {
		db = dao.DB
	}
	// Parent chain: previous commit that touched the same page file key.
	fileID := wikiFileID(in.DatasetID, in.PageType, in.Slug)

	commitID := common.GenerateUUID()

	operation := "modify"
	switch {
	case in.OldContent == "" && in.NewContent != "":
		operation = "add"
	case in.OldContent != "" && in.NewContent == "":
		// A page that lost its body was removed. The history has to say so, or a
		// restore cannot tell a page that was deleted from one that never existed -
		// and would bring back pages the version never had.
		operation = "delete"
	}
	diffText := unifiedDiff(in.OldContent, in.NewContent)
	if diffText == "" && operation != "delete" && !in.PageChanged {
		return nil, nil
	}
	// A delete stores no body: the page is gone, and the snapshot it would write
	// is the empty page that follows it, not the one it replaced.
	var contentAfterStorage, contentAfterLocation string
	if operation != "delete" {
		contentAfterStorage, contentAfterLocation = s.storePageSnapshot(ctx, in.DatasetID, pageSnapshotOf(in))
	}
	slugKwd := in.Slug
	pageTypeKwd := in.PageType

	item := &entity.FileCommitItem{
		ID:          common.GenerateUUID(),
		CommitID:    commitID,
		FileID:      fileID,
		Operation:   operation,
		Diff:        &diffText,
		SlugKwd:     &slugKwd,
		PageTypeKwd: &pageTypeKwd,
	}
	if contentAfterStorage != "" {
		item.ContentAfterStorage = &contentAfterStorage
	}
	if contentAfterLocation != "" {
		item.ContentAfterLocation = &contentAfterLocation
	}

	// Serialize parent selection with insertion in process so two concurrent
	// edits on the same page cannot both read the same parent and fork the
	// chain. This is backend-agnostic (works identically on MySQL and SQLite)
	// and cheaper than row-level DB locks.
	//
	// A standalone db handle is committed inside this function, so taking the
	// lock here covers the commit. A caller-owned transaction handle, however,
	// commits after this function returns; taking the lock here would release
	// it before that commit and let a concurrent edit fork the chain. Such
	// callers must wrap the transaction in WithPageCommitLock so the lock spans
	// the commit; the context token tells us the lock is already held (and must
	// not be re-acquired, since the mutex is not reentrant).
	if heldFileID, ok := ctx.Value(pageCommitLockKey{}).(string); ok {
		if heldFileID != fileID {
			return nil, fmt.Errorf("page commit lock held for %q, not %q", heldFileID, fileID)
		}
	} else if _, isTx := db.Statement.ConnPool.(gorm.TxCommitter); isTx {
		return nil, fmt.Errorf("passing a transaction handle to RecordPageEdit requires WithPageCommitLock")
	} else {
		mu := pageCommitLock(fileID)
		mu.Lock()
		defer mu.Unlock()
	}

	item.Seq = uint(pageCommitSeq.Add(1))

	var commit *entity.FileCommit
	// Read the parent inside the lock, on the shared connection, so it always
	// reflects the previously committed edit for this page.
	parentID, perr := s.commitItemDAO.GetLatestCommitIDByFileID(ctx, db, fileID)
	if perr != nil {
		return nil, fmt.Errorf("failed to resolve page commit parent: %w", perr)
	}

	title := utility.TruncateRunes(strings.TrimSpace(in.Title), common.NameLimit255)
	commit = &entity.FileCommit{
		ID:        commitID,
		FolderID:  in.DatasetID,
		Message:   title,
		AuthorID:  in.AuthorID,
		Title:     &title,
		Comments:  &in.Comments,
		FileCount: 1,
	}
	if parentID != "" {
		commit.ParentID = &parentID
	}
	// Stamp the row with the metadata database's clock, the timeline every other
	// history row is on (see entity.DBTimeMillis). A restore anchors on
	// dataset_version.create_time, so a commit stamped a few milliseconds ahead of
	// it by a fast local clock would fall outside the very version it was written
	// for - and the page would read as missing at that version. The local clock
	// stays as the fallback for a dialect the database clock cannot answer. A
	// caller that already knows which version row its entry belongs to pins the
	// stamp instead, so the entry cannot land after that row.
	stamp := in.CreateTime
	if stamp == nil {
		if dbStamp, err := entity.DBTimeMillis(db); err == nil {
			stamp = &dbStamp
		}
	}
	if stamp != nil {
		commit.CreateTime = stamp
		item.CreateTime = stamp
	}

	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if cerr := tx.Create(commit).Error; cerr != nil {
			return fmt.Errorf("failed to create page commit: %w", cerr)
		}
		if ierr := tx.Create(item).Error; ierr != nil {
			return fmt.Errorf("failed to create page commit item: %w", ierr)
		}
		return nil
	}); err != nil {
		return nil, err
	}

	return commit, nil
}

// pageSnapshotOf is the page a commit stores: the caller's whole page when it has
// one, otherwise the smallest page that still describes the edit - the body it
// wrote plus the identity the item already carries.
func pageSnapshotOf(in PageEditCommitInput) map[string]any {
	if len(in.Page) > 0 {
		page := make(map[string]any, len(in.Page)+3)
		for key, value := range in.Page {
			page[key] = value
		}
		applyPageSnapshotDefaults(page, in)
		return page
	}
	page := map[string]any{"content_with_weight": in.NewContent}
	applyPageSnapshotDefaults(page, in)
	return page
}

// applyPageSnapshotDefaults fills the fields the caller's page may leave out, so
// a snapshot always knows which page it belongs to and what it says.
func applyPageSnapshotDefaults(page map[string]any, in PageEditCommitInput) {
	if value, ok := page["slug_kwd"]; !ok || value == "" {
		page["slug_kwd"] = in.PageType + "/" + in.Slug
	}
	if value, ok := page["page_type_kwd"]; !ok || value == "" {
		page["page_type_kwd"] = in.PageType
	}
	if value, ok := page["title_kwd"]; !ok || value == "" {
		page["title_kwd"] = in.Title
	}
}

// storePageSnapshot saves a page version in the same dataset-scoped object layout
// used by Python's MinIO-backed artifact history. Missing storage is tolerated
// because page updates and audit rows are intentionally best-effort.
func (s *FileCommitService) storePageSnapshot(ctx context.Context, datasetID string, page map[string]any) (string, string) {
	storageImpl := storage.GetStorageFactory().GetStorage()
	if storageImpl == nil {
		return "", ""
	}
	encoded, err := json.Marshal(pageSnapshot{Format: pageSnapshotFormat, Page: page})
	if err != nil {
		common.Warn("Failed to encode wiki page snapshot", zap.Error(err))
		return "", ""
	}
	hash := sha256.Sum256(encoded)
	location := wikiCommitBucketPrefix + "/" + hex.EncodeToString(hash[:])
	if err := storageImpl.Put(ctx, datasetID, location, encoded); err != nil {
		common.Warn("Failed to store wiki page snapshot", zap.Error(err))
		return "", ""
	}
	return wikiContentStorage, location
}

// decodePageSnapshot reads the object a commit points at. An object that carries
// no format version is a body written before snapshots existed, so it is read as
// content rather than refused: the history is append-only and its older half
// cannot be rewritten into the new shape.
func decodePageSnapshot(raw []byte) map[string]any {
	var snapshot pageSnapshot
	if err := json.Unmarshal(raw, &snapshot); err == nil && snapshot.Format > 0 && snapshot.Page != nil {
		return snapshot.Page
	}
	return map[string]any{"content_with_weight": string(raw)}
}

// pageCommitLocks is a per-page-file-key mutex registry that serializes
// RecordPageEdit calls for the same page. Entries are retained for the process
// lifetime (bounded by the number of distinct pages edited).
var pageCommitLocks sync.Map // fileID -> *sync.Mutex

func pageCommitLock(fileID string) *sync.Mutex {
	v, _ := pageCommitLocks.LoadOrStore(fileID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// pageCommitLockKey is the context key carrying the fileID whose page lock the
// caller already holds. It lets RecordPageEdit avoid re-locking a non-reentrant
// mutex when invoked inside WithPageCommitLock.
type pageCommitLockKey struct{}

// WithPageCommitLock runs fn while holding the per-page serialization lock for
// the page identified by datasetID/pageType/slug. Callers that pass a
// transaction handle to RecordPageEdit MUST wrap the transaction with this
// function: the lock is then held until fn returns, i.e. after the caller
// commits or rolls back, so a concurrent edit cannot resolve the parent from
// committed data while this transaction's parent write is still uncommitted.
// Standalone callers need not use this wrapper — RecordPageEdit takes the lock
// itself for them.
func WithPageCommitLock(ctx context.Context, datasetID, pageType, slug string, fn func(context.Context) error) error {
	fileID := wikiFileID(datasetID, pageType, slug)
	mu := pageCommitLock(fileID)
	mu.Lock()
	defer mu.Unlock()
	return fn(context.WithValue(ctx, pageCommitLockKey{}, fileID))
}

// ListPageCommits lists audit commits for a specific wiki/skill page and
// returns them in the row shape the wiki version-history UI consumes
// (Python list_page_commits parity), including author nicknames.
func (s *FileCommitService) ListPageCommits(ctx context.Context, datasetID, pageType, slug string, page, pageSize int) ([]*entity.WikiPageCommit, int64, error) {
	items, err := s.commitItemDAO.ListByFileID(ctx, dao.DB, wikiFileID(datasetID, pageType, slug))
	if err != nil {
		return nil, 0, err
	}
	commitIDs := make([]string, 0, len(items))
	for _, it := range items {
		commitIDs = append(commitIDs, it.CommitID)
	}
	if len(commitIDs) == 0 {
		return []*entity.WikiPageCommit{}, 0, nil
	}

	commits, total, err := s.commitDAO.ListByIDs(ctx, dao.DB, commitIDs, page, pageSize)
	if err != nil {
		return nil, 0, err
	}

	// Resolve author nicknames for all distinct authors in one batched
	// lookup (Python list_page_commits parity: a single IN query); a failed
	// lookup degrades to empty nicknames instead of failing the listing.
	authorIDs := make([]string, 0, len(commits))
	seenAuthors := make(map[string]struct{}, len(commits))
	for _, c := range commits {
		if c.AuthorID == "" {
			continue
		}
		if _, ok := seenAuthors[c.AuthorID]; ok {
			continue
		}
		seenAuthors[c.AuthorID] = struct{}{}
		authorIDs = append(authorIDs, c.AuthorID)
	}
	nicknames := make(map[string]string, len(authorIDs))
	if len(authorIDs) > 0 {
		if resolved, uerr := dao.NewUserDAO().GetNicknamesByIDs(ctx, dao.DB, authorIDs); uerr == nil {
			nicknames = resolved
		}
	}

	// The page's own chain numbers the edits a reader sees: the first one is v1,
	// and a later page of the history keeps the absolute number instead of
	// restarting at 1. Read here rather than stored, because the chain is what
	// orders the edits - a commit row only knows its clock.
	numbered, _ := s.PageCommitPositions(ctx, datasetID, []PageRef{{PageType: pageType, Slug: slug}})
	positions := numbered[WikiPageKey(pageType, slug)]

	rows := make([]*entity.WikiPageCommit, 0, len(commits))
	for _, c := range commits {
		row := &entity.WikiPageCommit{
			ID:           c.ID,
			UserID:       c.AuthorID,
			CreateTime:   c.CreateTime,
			CreateDate:   c.CreateDate,
			UserNickname: nicknames[c.AuthorID],
		}
		if position, ok := positions[c.ID]; ok {
			row.Version = &position
		}
		if c.Title != nil {
			row.Title = *c.Title
		}
		if c.Comments != nil {
			row.Comments = *c.Comments
		}
		rows = append(rows, row)
	}
	return rows, total, nil
}

// PageRef names one wiki page: its type and bare slug.
type PageRef struct {
	PageType string
	Slug     string
}

// PageChainEntry is one commit in a page's own chain, oldest first.
type PageChainEntry struct {
	CommitID string
	// CreateTime is the commit's stamp; nil for a row the column predates.
	CreateTime *int64
	Operation  string
}

// PageChains reads the commit chain of every page named, oldest first, keyed by
// WikiPageKey. One query covers all of them, so a version or a restore that names
// hundreds of pages costs what one page costs.
//
// The error belongs to the batch: a partial answer would number some pages and
// leave others unnumbered for no visible reason.
func (s *FileCommitService) PageChains(ctx context.Context, datasetID string, pages []PageRef) (map[string][]PageChainEntry, error) {
	if datasetID == "" || len(pages) == 0 || dao.DB == nil {
		return nil, nil
	}
	fileIDs := make([]string, 0, len(pages))
	pageKeys := make(map[string]string, len(pages))
	for _, page := range pages {
		if page.PageType == "" || page.Slug == "" {
			continue
		}
		fileID := wikiFileID(datasetID, page.PageType, page.Slug)
		if _, seen := pageKeys[fileID]; seen {
			continue
		}
		pageKeys[fileID] = WikiPageKey(page.PageType, page.Slug)
		fileIDs = append(fileIDs, fileID)
	}
	if len(fileIDs) == 0 {
		return nil, nil
	}
	rows, err := s.commitDAO.PageCommitRows(ctx, dao.DB, datasetID, fileIDs)
	if err != nil {
		return nil, err
	}
	chains := make(map[string][]PageChainEntry, len(fileIDs))
	for _, row := range rows {
		key, ok := pageKeys[row.FileID]
		if !ok || row.CommitID == "" {
			continue
		}
		entry := PageChainEntry{CommitID: row.CommitID, Operation: row.Operation.String}
		if row.CreateTime.Valid {
			at := row.CreateTime.Int64
			entry.CreateTime = &at
		}
		chains[key] = append(chains[key], entry)
	}
	return chains, nil
}

// ChainPositions numbers a page's chain: its first edit is v1. A commit that
// touched the page twice repeats in the chain and is counted once.
func ChainPositions(chain []PageChainEntry) map[string]int {
	positions := make(map[string]int, len(chain))
	position := 0
	for _, entry := range chain {
		if entry.CommitID == "" {
			continue
		}
		if _, seen := positions[entry.CommitID]; seen {
			continue
		}
		position++
		positions[entry.CommitID] = position
	}
	return positions
}

// PageCommitPositions numbers several pages' chains in one query, keyed by
// WikiPageKey and then by commit id. Each page numbers its edits from v1.
func (s *FileCommitService) PageCommitPositions(ctx context.Context, datasetID string, pages []PageRef) (map[string]map[string]int, error) {
	chains, err := s.PageChains(ctx, datasetID, pages)
	if err != nil {
		return nil, err
	}
	positions := make(map[string]map[string]int, len(chains))
	for key, chain := range chains {
		positions[key] = ChainPositions(chain)
	}
	return positions, nil
}

// WikiPageKey is how one page is keyed across the history: the page type and the
// bare slug. The key is built rather than read because the two are stored apart -
// the page type in page_type_kwd beside a bare slug_kwd, or both joined as
// "page_type/slug" inside slug_kwd - and a key that does not match what
// PageContentsUntil reports would silently prune every page away.
func WikiPageKey(pageType, slug string) string {
	if pageType == "" {
		return strings.TrimPrefix(slug, "/")
	}
	return pageType + "/" + strings.TrimPrefix(slug, pageType+"/")
}

// PageSlugsChangedSince names the pages whose commit chain moved at or after the
// given time, keyed by WikiPageKey. A restore uses it to leave the pages that
// cannot differ from the state it is putting back alone: only a page whose history
// moved past the anchor holds something the anchor does not describe.
//
// A row written before the page columns existed names its page only through the
// file key, and splitWikiPageFileID is what reads that shape back - the same
// helper PageContentsUntil uses, so a page is named the same way on both sides and
// the key a restore compares against matches. Skipping those rows would report the
// page as unmoved, and the restore would leave the edit in place.
func (s *FileCommitService) PageSlugsChangedSince(ctx context.Context, datasetID string, sinceMillis int64) (map[string]struct{}, error) {
	if datasetID == "" {
		return nil, nil
	}
	var rows []struct {
		FileID      string
		SlugKwd     sql.NullString
		PageTypeKwd sql.NullString
	}
	if err := dao.DB.WithContext(ctx).
		Table("file_commit_item AS item").
		Select("DISTINCT item.file_id, item.slug_kwd, item.page_type_kwd").
		Joins("JOIN file_commit AS commit_row ON commit_row.id = item.commit_id").
		Where("commit_row.folder_id = ? AND commit_row.create_time IS NOT NULL AND commit_row.create_time >= ?", datasetID, sinceMillis).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	changed := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		pageType, slug, ok := splitWikiPageFileID(datasetID, wikiPageCommitRow{
			FileID:      row.FileID,
			PageTypeKwd: row.PageTypeKwd,
			SlugKwd:     row.SlugKwd,
		})
		if !ok {
			continue
		}
		changed[WikiPageKey(pageType, slug)] = struct{}{}
	}
	return changed, nil
}

// PageCommitAt names the commit a page's chain stood at atMillis: the newest entry
// at or before the moment, for a caller that has the moment but not the commit.
// A deletion there means the page did not exist then, so nothing is named; a row
// with no clock cannot be placed and is passed over.
func PageCommitAt(chain []PageChainEntry, atMillis int64) (string, bool) {
	if atMillis <= 0 {
		return "", false
	}
	for i := len(chain) - 1; i >= 0; i-- {
		entry := chain[i]
		if entry.CreateTime == nil || *entry.CreateTime > atMillis {
			continue
		}
		// The newest entry at or before the anchor decides, whatever it says.
		if entry.Operation == "delete" || entry.CommitID == "" {
			return "", false
		}
		return entry.CommitID, true
	}
	return "", false
}

// unifiedDiff produces a standard unified diff that can be parsed by the
// frontend's wiki diff renderer and Python's artifact history implementation.
// The implementation is shared with the chunk version diff endpoint.
func unifiedDiff(oldText, newText string) string {
	return utility.UnifiedDiff(oldText, newText)
}

// ListCommits lists commits for a workspace folder with pagination
func (s *FileCommitService) ListCommits(ctx context.Context, folderID string, page, pageSize int, orderBy string, desc bool) ([]*entity.FileCommit, int64, error) {
	return s.commitDAO.ListByFolderID(ctx, dao.DB, folderID, page, pageSize, orderBy, desc)
}

// GetCommit gets a single commit by ID
func (s *FileCommitService) GetCommit(ctx context.Context, commitID string) (*entity.FileCommit, error) {
	return s.commitDAO.GetByID(ctx, dao.DB, commitID)
}

// GetPageCommitDetail returns the flat artifact-page commit shape shared by
// the Python API and the wiki version-history frontend.
func (s *FileCommitService) GetPageCommitDetail(ctx context.Context, datasetID, commitID string) (*entity.WikiPageCommitDetail, error) {
	commit, err := s.commitDAO.GetByID(ctx, dao.DB, commitID)
	if err != nil {
		return nil, err
	}
	if commit.FolderID != datasetID || commit.Title == nil {
		return nil, common.ErrNotFound
	}

	items, err := s.commitItemDAO.ListByCommitID(ctx, dao.DB, commitID)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, common.ErrNotFound
	}
	item := items[0]

	tenantID := ""
	if s.kbDAO != nil {
		kb, kerr := s.kbDAO.GetByID(ctx, dao.DB, datasetID)
		if kerr != nil {
			return nil, kerr
		}
		tenantID = kb.TenantID
	}

	pageType := ""
	if item.PageTypeKwd != nil {
		pageType = *item.PageTypeKwd
	}
	slug := ""
	if item.SlugKwd != nil {
		slug = *item.SlugKwd
	}
	diff := ""
	if item.Diff != nil {
		diff = *item.Diff
	}
	title := ""
	if commit.Title != nil {
		title = *commit.Title
	}
	comments := ""
	if commit.Comments != nil {
		comments = *commit.Comments
	}

	var userID *string
	if commit.AuthorID != "" {
		authorID := commit.AuthorID
		userID = &authorID
	}
	nickname := ""
	if commit.AuthorID != "" {
		if resolved, nerr := dao.NewUserDAO().GetNicknameByID(ctx, dao.DB, commit.AuthorID); nerr == nil {
			nickname = resolved
		}
	}

	return &entity.WikiPageCommitDetail{
		ID:           commit.ID,
		TenantID:     tenantID,
		KBID:         datasetID,
		PageType:     pageType,
		Slug:         slug,
		UserID:       userID,
		UserNickname: nickname,
		Title:        title,
		Comments:     comments,
		Diff:         diff,
		ContentAfter: s.readPageContent(ctx, datasetID, tenantID, pageType, slug, item),
		CreateTime:   commit.CreateTime,
		CreateDate:   commit.CreateDate,
	}, nil
}

func (s *FileCommitService) readPageContent(ctx context.Context, datasetID, tenantID, pageType, slug string, item *entity.FileCommitItem) string {
	if item != nil && item.ContentAfterStorage != nil && item.ContentAfterLocation != nil {
		storageKind := *item.ContentAfterStorage
		location := *item.ContentAfterLocation
		switch storageKind {
		case wikiContentStorage, "minio_storage":
			if storageImpl := storage.GetStorageFactory().GetStorage(); storageImpl != nil {
				if stored, err := storageImpl.Get(ctx, datasetID, location); err == nil {
					// The object is a whole-page snapshot; the detail view wants the
					// body, and an object written before snapshots existed is the body
					// itself (see decodePageSnapshot).
					return metadataStringOf(decodePageSnapshot(stored), "content_with_weight")
				}
			}
		case "es":
			if docEngine := engine.Get(); docEngine != nil && tenantID != "" {
				raw, err := docEngine.GetChunk(ctx, wikiIndexName(tenantID), location, []string{datasetID})
				if err == nil {
					if content := pageContentValue(raw); content != "" {
						return content
					}
				}
			}
		}
	}

	// Older Go page commits referenced the live page document instead of a
	// content snapshot. Keep those records readable while all new commits use
	// the snapshot path above.
	return s.readCurrentPageContent(ctx, tenantID, datasetID, pageType, slug)
}

func (s *FileCommitService) readCurrentPageContent(ctx context.Context, tenantID, datasetID, pageType, slug string) string {
	if tenantID == "" || datasetID == "" || pageType == "" || slug == "" {
		return ""
	}
	docEngine := engine.Get()
	if docEngine == nil {
		return ""
	}
	slugKwd := slug
	if !strings.HasPrefix(slugKwd, pageType+"/") {
		slugKwd = pageType + "/" + slugKwd
	}
	result, err := docEngine.Search(ctx, &enginetypes.SearchRequest{
		IndexNames:   []string{wikiIndexName(tenantID)},
		KbIDs:        []string{datasetID},
		Limit:        1,
		SelectFields: []string{"id", "content_with_weight"},
		Filter: map[string]interface{}{
			"type_kwd":      []string{"wiki_page"},
			"page_type_kwd": []string{pageType},
			"slug_kwd":      []string{slugKwd},
			"available_int": 1,
		},
	})
	if err != nil {
		common.Warn("failed to read current Wiki page content", zap.Error(err))
		return ""
	}
	if result == nil || len(result.Chunks) == 0 {
		return ""
	}
	row := result.Chunks[0]
	if content := enginetypes.WikiPageContent(row); content != "" {
		return content
	}
	raw, err := docEngine.GetChunk(ctx, wikiIndexName(tenantID), pageContentValue(row["id"]), []string{datasetID})
	if err != nil {
		common.Warn("failed to read stored Wiki page content", zap.Error(err))
		return ""
	}
	stored, _ := raw.(map[string]interface{})
	return enginetypes.WikiPageContent(stored)
}

func pageContentValue(value interface{}) string {
	switch v := value.(type) {
	case string:
		return v
	case []string:
		if len(v) > 0 {
			return v[0]
		}
	case []interface{}:
		if len(v) > 0 {
			if first, ok := v[0].(string); ok {
				return first
			}
		}
	}
	return ""
}

func wikiIndexName(tenantID string) string {
	return "ragflow_" + tenantID
}

// ListCommitFiles lists all file change items for a commit
func (s *FileCommitService) ListCommitFiles(ctx context.Context, commitID string) ([]*entity.FileCommitItem, error) {
	return s.commitItemDAO.ListByCommitID(ctx, dao.DB, commitID)
}

// DiffCommits compares two commits and returns the diff
func (s *FileCommitService) DiffCommits(ctx context.Context, fromID, toID string) ([]entity.DiffEntry, error) {
	fromCommit, err := s.commitDAO.GetByID(ctx, dao.DB, fromID)
	if err != nil {
		return nil, err
	}
	toCommit, err := s.commitDAO.GetByID(ctx, dao.DB, toID)
	if err != nil {
		return nil, err
	}
	if fromCommit.FolderID != toCommit.FolderID {
		return nil, fmt.Errorf("commits belong to different workspaces")
	}
	fromMap, err := activeCommitFiles(fromCommit)
	if err != nil {
		return nil, err
	}
	toMap, err := activeCommitFiles(toCommit)
	if err != nil {
		return nil, err
	}

	allFileIDs := make(map[string]bool)
	for fid := range fromMap {
		allFileIDs[fid] = true
	}
	for fid := range toMap {
		allFileIDs[fid] = true
	}

	// Sort for deterministic output
	var sortedIDs []string
	for fid := range allFileIDs {
		sortedIDs = append(sortedIDs, fid)
	}
	sort.Strings(sortedIDs)

	diff := make([]entity.DiffEntry, 0)
	for _, fid := range sortedIDs {
		fromFile := fromMap[fid]
		toFile := toMap[fid]

		entry := entity.DiffEntry{FileID: fid, FileName: fid}
		if fromFile != nil {
			entry.FileName = fromFile.Name
			if fromFile.Hash != "" {
				entry.OldHash = &fromFile.Hash
			}
			if fromFile.Location != "" {
				entry.OldLocation = &fromFile.Location
			}
		}
		if toFile != nil {
			entry.FileName = toFile.Name
			if toFile.Hash != "" {
				entry.NewHash = &toFile.Hash
			}
			if toFile.Location != "" {
				entry.NewLocation = &toFile.Location
			}
		}

		switch {
		case toFile == nil:
			entry.Operation = "delete"
		case fromFile == nil:
			entry.Operation = "add"
		case fromFile.Hash != toFile.Hash:
			entry.Operation = "modify"
		case fromFile.Name != toFile.Name:
			entry.Operation = "rename"
		}

		if entry.Operation != "" {
			diff = append(diff, entry)
		}
	}

	return diff, nil
}

// activeCommitFiles reads the cumulative snapshot, excluding deletion tombstones.
func activeCommitFiles(commit *entity.FileCommit) (map[string]*entity.TreeNode, error) {
	if commit.TreeState == nil {
		return nil, fmt.Errorf("commit %s has no tree snapshot", commit.ID)
	}
	var files map[string]*entity.TreeNode
	if err := json.Unmarshal([]byte(*commit.TreeState), &files); err != nil {
		return nil, fmt.Errorf("invalid tree snapshot for commit %s: %w", commit.ID, err)
	}
	if files == nil {
		return nil, fmt.Errorf("invalid tree snapshot for commit %s", commit.ID)
	}
	for id, file := range files {
		if file == nil || (file.Status != "0" && file.Status != "1") {
			return nil, fmt.Errorf("invalid tree entry %s in commit %s", id, commit.ID)
		}
		if file.Status == "0" {
			delete(files, id)
		}
	}
	return files, nil
}

// GetUncommittedChanges gets uncommitted changes for a workspace folder.
// Recursively scans all sub-folders.
func (s *FileCommitService) GetUncommittedChanges(ctx context.Context, folderID string) ([]entity.DiffEntry, error) {
	// Get latest commit tree state
	latest, err := s.commitDAO.GetLatestByFolderID(ctx, dao.DB, folderID)
	committedFiles := make(map[string]map[string]interface{})
	if err == nil && latest != nil && latest.TreeState != nil {
		var treeData map[string]interface{}
		if jsonErr := json.Unmarshal([]byte(*latest.TreeState), &treeData); jsonErr == nil {
			for k, v := range treeData {
				if m, ok := v.(map[string]interface{}); ok {
					committedFiles[k] = m
				}
			}
		}
	}

	// Get all live files recursively under this folder
	liveMap := s.collectAllFilesRecursive(ctx, folderID)

	var changes []entity.DiffEntry
	processed := make(map[string]bool)

	// Check committed files for modifications and deletions
	for fid, committedEntry := range committedFiles {
		processed[fid] = true
		if committedEntry["status"] == "0" {
			continue
		}

		if liveFile, ok := liveMap[fid]; ok {
			liveHash := computeLiveFileHash(ctx, folderID, fid, liveFile)
			committedHash := ""
			if h, ok := committedEntry["hash"].(string); ok {
				committedHash = h
			}
			if liveHash != "" && liveHash != committedHash {
				changes = append(changes, entity.DiffEntry{
					FileID:    fid,
					FileName:  liveFile.Name,
					Operation: "modify",
				})
			}
		} else {
			name := ""
			if n, ok := committedEntry["name"].(string); ok {
				name = n
			}
			changes = append(changes, entity.DiffEntry{
				FileID:    fid,
				FileName:  name,
				Operation: "delete",
			})
		}
	}

	// Check for newly added files
	for _, liveFile := range liveMap {
		if !processed[liveFile.ID] {
			changes = append(changes, entity.DiffEntry{
				FileID:    liveFile.ID,
				FileName:  liveFile.Name,
				Operation: "add",
			})
		}
	}

	return changes, nil
}

// collectAllFilesRecursive recursively collects all non-folder files under a folder.
func (s *FileCommitService) collectAllFilesRecursive(ctx context.Context, folderID string) map[string]*entity.File {
	result := make(map[string]*entity.File)
	// Direct files (non-folder)
	files, _ := s.fileDAO.ListNonFolderByParentID(ctx, dao.DB, folderID)
	for _, f := range files {
		result[f.ID] = f
	}
	// Sub-folders — recurse
	subFolders, _ := s.fileDAO.ListFolderByParentID(ctx, dao.DB, folderID)
	for _, sf := range subFolders {
		sub := s.collectAllFilesRecursive(ctx, sf.ID)
		for k, v := range sub {
			result[k] = v
		}
	}
	return result
}

// GetCommitTree gets the tree state snapshot for a commit as a hierarchical tree.
func (s *FileCommitService) GetCommitTree(ctx context.Context, commitID string) (map[string]interface{}, error) {
	commit, err := s.commitDAO.GetByID(ctx, dao.DB, commitID)
	if err != nil {
		return nil, err
	}
	if commit.TreeState == nil {
		return map[string]interface{}{"id": commit.FolderID, "name": "", "type": "folder", "children": []interface{}{}}, nil
	}
	var flat map[string]interface{}
	if err = json.Unmarshal([]byte(*commit.TreeState), &flat); err != nil {
		return nil, err
	}
	return s.buildHierarchicalTree(ctx, flat, commit.FolderID), nil
}

// buildHierarchicalTree builds a recursive tree from a flat tree_state map.
// Sub-folder hierarchy is resolved from the File table's parent_id.
func (s *FileCommitService) buildHierarchicalTree(ctx context.Context, flat map[string]interface{}, rootFolderID string) map[string]interface{} {
	// Collect all unique folder IDs
	folderIDs := map[string]bool{rootFolderID: true}
	for _, v := range flat {
		if entry, ok := v.(map[string]interface{}); ok {
			pid, _ := entry["parent_id"].(string)
			if pid == "" {
				pid = rootFolderID
			}
			folderIDs[pid] = true
		}
	}

	// Build folder parent map from File table
	folderParentMap := make(map[string]string)
	for fid := range folderIDs {
		if fid != rootFolderID {
			if f, err := s.fileDAO.GetByID(ctx, dao.DB, fid); err == nil {
				folderParentMap[fid] = f.ParentID
			}
		}
	}

	// Group file entries by parent_id
	filesByParent := make(map[string][]string)
	fileEntries := make(map[string]map[string]interface{})
	for fid, v := range flat {
		entry, ok := v.(map[string]interface{})
		if !ok {
			continue
		}
		pid, _ := entry["parent_id"].(string)
		if pid == "" {
			pid = rootFolderID
		}
		filesByParent[pid] = append(filesByParent[pid], fid)
		fileEntries[fid] = entry
	}

	// Group sub-folders by their parent
	childrenByFolder := make(map[string][]string)
	for sfid, ppid := range folderParentMap {
		childrenByFolder[ppid] = append(childrenByFolder[ppid], sfid)
	}

	var buildNode func(nodeID string) map[string]interface{}
	buildNode = func(nodeID string) map[string]interface{} {
		nodeName := nodeID
		if f, err := s.fileDAO.GetByID(ctx, dao.DB, nodeID); err == nil {
			nodeName = f.Name
		}
		node := map[string]interface{}{
			"id":       nodeID,
			"name":     nodeName,
			"type":     "folder",
			"children": []interface{}{},
		}

		// File children
		for _, fid := range filesByParent[nodeID] {
			entry := fileEntries[fid]
			fn := map[string]interface{}{
				"id":     fid,
				"name":   entry["name"],
				"type":   "file",
				"hash":   entry["hash"],
				"size":   entry["size"],
				"status": entry["status"],
			}
			if loc, ok := entry["location"].(string); ok && loc != "" {
				fn["location"] = loc
			}
			node["children"] = append(node["children"].([]interface{}), fn)
		}
		// Sub-folder children
		for _, sfid := range childrenByFolder[nodeID] {
			child := buildNode(sfid)
			node["children"] = append(node["children"].([]interface{}), child)
		}
		return node
	}

	return buildNode(rootFolderID)
}

// GetCommitFileContent gets file content as it existed in a given commit
func (s *FileCommitService) GetCommitFileContent(ctx context.Context, folderID, commitID, fileID string) ([]byte, error) {
	commit, err := s.commitDAO.GetByID(ctx, dao.DB, commitID)
	if err != nil {
		return nil, fmt.Errorf("commit not found: %w", err)
	}
	if commit.FolderID != folderID {
		return nil, fmt.Errorf("commit not found in workspace")
	}
	files, err := activeCommitFiles(commit)
	if err != nil {
		return nil, err
	}
	file := files[fileID]
	if file == nil {
		return nil, fmt.Errorf("file not found in commit")
	}
	if file.Hash == "" || file.Location == "" {
		return nil, fmt.Errorf("file has no content in this commit")
	}

	storageImpl := storage.GetStorageFactory().GetStorage()
	if storageImpl == nil {
		return nil, fmt.Errorf("storage not initialized")
	}

	blob, err := storageImpl.Get(ctx, commit.FolderID, file.Location)
	if err != nil {
		return nil, fmt.Errorf("failed to read file content from storage: %w", err)
	}

	return blob, nil
}

// GetFileVersionHistory gets version history for a specific file
func (s *FileCommitService) GetFileVersionHistory(ctx context.Context, fileID string) ([]entity.VersionEntry, error) {
	items, err := s.commitItemDAO.ListByFileID(ctx, dao.DB, fileID)
	if err != nil {
		return nil, err
	}

	var versions []entity.VersionEntry
	for _, item := range items {
		var commit *entity.FileCommit
		commit, err = s.commitDAO.GetByID(ctx, dao.DB, item.CommitID)
		if err != nil {
			continue
		}

		h := ""
		if item.NewHash != nil {
			h = *item.NewHash
		} else if item.OldHash != nil {
			h = *item.OldHash
		}

		versions = append(versions, entity.VersionEntry{
			CommitID:   item.CommitID,
			Operation:  item.Operation,
			Hash:       h,
			CreateTime: commit.CreateTime,
			Message:    commit.Message,
		})
	}

	return versions, nil
}

// computeLiveFileHash computes the SHA256 hash of current file content from storage
func computeLiveFileHash(ctx context.Context, folderID, fileID string, file *entity.File) string {
	if file.Location == nil || *file.Location == "" {
		return ""
	}

	storageImpl := storage.GetStorageFactory().GetStorage()
	if storageImpl == nil {
		return ""
	}

	data, err := storageImpl.Get(ctx, folderID, *file.Location)
	if err != nil {
		return ""
	}

	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}
