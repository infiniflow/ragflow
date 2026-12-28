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

package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// FSStorage stores objects as files under a root directory.
// Layout: {root}/{bucket}/{key}. Path traversal is rejected.
type FSStorage struct {
	root string
}

// NewFSStorage creates a filesystem backend rooted at root.
func NewFSStorage(root string) (*FSStorage, error) {
	cleaned := filepath.Clean(strings.TrimSpace(root))
	if cleaned == "" || cleaned == "." {
		return nil, fmt.Errorf("fs storage: root is required")
	}
	if err := os.MkdirAll(cleaned, 0o700); err != nil {
		return nil, fmt.Errorf("fs storage: create root: %w", err)
	}
	return &FSStorage{root: cleaned}, nil
}

func (s *FSStorage) Type() string { return "fs" }

func (s *FSStorage) Root() string { return s.root }

func (s *FSStorage) Health(ctx context.Context) bool {
	if err := ctx.Err(); err != nil {
		return false
	}
	probe := filepath.Join(s.root, ".health")
	if err := os.WriteFile(probe, []byte("ok"), 0o600); err != nil {
		return false
	}
	_ = os.Remove(probe)
	return true
}

func (s *FSStorage) Put(ctx context.Context, bucket, fnm string, binary []byte, tenantID ...string) error {
	path, err := s.objectPath(bucket, fnm)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	stagingDir := filepath.Join(s.root, ".staging", bucket)
	if err := os.MkdirAll(stagingDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stagingDir, "put-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(binary); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	return nil
}

func (s *FSStorage) Get(ctx context.Context, bucket, fnm string, tenantID ...string) ([]byte, error) {
	path, err := s.objectPath(bucket, fnm)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

func (s *FSStorage) Remove(ctx context.Context, bucket, fnm string, tenantID ...string) error {
	path, err := s.objectPath(bucket, fnm)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	err = os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (s *FSStorage) ObjExist(ctx context.Context, bucket, fnm string, tenantID ...string) bool {
	exists, err := s.ObjectExists(ctx, bucket, fnm)
	return err == nil && exists
}

func (s *FSStorage) ObjectExists(ctx context.Context, bucket, fnm string) (bool, error) {
	path, err := s.objectPath(bucket, fnm)
	if err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	_, err = os.Stat(path)
	if err == nil {
		return true, nil
	}
	if isMissingPath(err) {
		return false, nil
	}
	return false, err
}

func (s *FSStorage) ListObjects(ctx context.Context, bucket string, tenantID ...string) ([]string, error) {
	dir, err := s.bucketPath(bucket)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var keys []string
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			return relErr
		}
		keys = append(keys, filepath.ToSlash(rel))
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return keys, nil
}

func (s *FSStorage) GetPresignedURL(ctx context.Context, bucket, fnm string, expires time.Duration, tenantID ...string) (string, error) {
	path, err := s.objectPath(bucket, fnm)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if _, err := os.Stat(path); err != nil {
		return "", err
	}
	return "file://" + filepath.ToSlash(path), nil
}

func (s *FSStorage) BucketExists(ctx context.Context, bucket string) bool {
	ok, err := s.BucketExistsWithError(ctx, bucket)
	return err == nil && ok
}

func (s *FSStorage) BucketExistsWithError(ctx context.Context, bucket string) (bool, error) {
	dir, err := s.bucketPath(bucket)
	if err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	info, err := os.Stat(dir)
	if err == nil {
		return info.IsDir(), nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

func (s *FSStorage) RemoveBucket(ctx context.Context, bucket string) error {
	dir, err := s.bucketPath(bucket)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

func (s *FSStorage) RemoveEmptyBucket(ctx context.Context, bucket string) error {
	keys, err := s.ListObjects(ctx, bucket)
	if err != nil {
		return err
	}
	if len(keys) > 0 {
		return fmt.Errorf("bucket %s is not empty", bucket)
	}
	dir, err := s.bucketPath(bucket)
	if err != nil {
		return err
	}
	return removeEmptyTree(dir)
}

func removeEmptyTree(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			if err := removeEmptyTree(path); err != nil {
				return err
			}
			continue
		}
		return fmt.Errorf("bucket directory %s is not empty", dir)
	}
	if err := os.Remove(dir); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (s *FSStorage) Copy(ctx context.Context, srcBucket, srcPath, destBucket, destPath string) bool {
	data, err := s.Get(ctx, srcBucket, srcPath)
	if err != nil {
		return false
	}
	return s.Put(ctx, destBucket, destPath, data) == nil
}

func (s *FSStorage) Move(ctx context.Context, srcBucket, srcPath, destBucket, destPath string) bool {
	return moveWithRollback(ctx, srcBucket, srcPath, destBucket, destPath,
		func() bool { return s.ObjExist(ctx, srcBucket, srcPath) },
		func() bool { return s.Copy(ctx, srcBucket, srcPath, destBucket, destPath) },
		func(rctx context.Context) error { return s.Remove(rctx, srcBucket, srcPath) },
		func(rctx context.Context) error { return s.Remove(rctx, destBucket, destPath) },
	)
}

func (s *FSStorage) Close() error { return nil }

func (s *FSStorage) bucketPath(bucket string) (string, error) {
	if err := validateStorageSegment(bucket); err != nil {
		return "", err
	}
	return filepath.Join(s.root, bucket), nil
}

func (s *FSStorage) objectPath(bucket, fnm string) (string, error) {
	dir, err := s.bucketPath(bucket)
	if err != nil {
		return "", err
	}
	key := strings.TrimSpace(fnm)
	if key == "" {
		return "", fmt.Errorf("fs storage: key is required")
	}
	cleaned := filepath.Clean(filepath.FromSlash(key))
	if cleaned == "." || filepath.IsAbs(cleaned) || pathHasDotDotSegment(cleaned) {
		return "", fmt.Errorf("fs storage: invalid key")
	}
	full := filepath.Join(dir, cleaned)
	rel, err := filepath.Rel(dir, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("fs storage: invalid key")
	}
	if err := s.rejectEscapingSymlink(full); err != nil {
		return "", err
	}
	return full, nil
}

func (s *FSStorage) rejectEscapingSymlink(path string) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		if isMissingPath(err) {
			ancestor, ancestorErr := nearestExistingAncestor(path)
			if ancestorErr != nil {
				return ancestorErr
			}
			return s.ensureInsideRoot(ancestor)
		}
		return err
	}
	return s.ensureInsideRoot(resolved)
}

func pathHasDotDotSegment(path string) bool {
	for _, segment := range strings.Split(path, string(filepath.Separator)) {
		if segment == ".." {
			return true
		}
	}
	return false
}

func isMissingPath(err error) bool {
	if err == nil {
		return false
	}
	if os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR) {
		return true
	}
	var pathErr *os.PathError
	return errors.As(err, &pathErr) && (os.IsNotExist(pathErr) || errors.Is(pathErr.Err, syscall.ENOTDIR))
}

func nearestExistingAncestor(path string) (string, error) {
	current := path
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			return resolved, nil
		}
		if !isMissingPath(err) {
			return "", err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", err
		}
		current = parent
	}
}

func (s *FSStorage) ensureInsideRoot(path string) error {
	root, err := filepath.EvalSymlinks(s.root)
	if err != nil {
		root = s.root
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("fs storage: path escapes root")
	}
	pathAbs, err := filepath.Abs(path)
	if err != nil {
		return fmt.Errorf("fs storage: path escapes root")
	}
	rel, err := filepath.Rel(rootAbs, pathAbs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("fs storage: path escapes root")
	}
	return nil
}

func validateStorageSegment(value string) error {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return fmt.Errorf("fs storage: bucket is required")
	}
	if strings.Contains(trimmed, "..") || strings.ContainsAny(trimmed, `/\`) {
		return fmt.Errorf("fs storage: invalid bucket")
	}
	return nil
}
