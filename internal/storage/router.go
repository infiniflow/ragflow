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
	"sync"
	"time"
)

// BucketProfileLookup returns the storage profile name for a bucket.
// Dataset ids are buckets. An empty result uses the default backend.
type BucketProfileLookup func(bucket string) string

// RoutingStorage sends each bucket to a named profile backend or to primary.
type RoutingStorage struct {
	primary  Storage
	profiles map[string]Storage
	lookup   BucketProfileLookup
	cache    sync.Map
}

// NewRoutingStorage wraps primary with optional named profile backends.
func NewRoutingStorage(primary Storage, profiles map[string]Storage, lookup BucketProfileLookup) *RoutingStorage {
	copied := make(map[string]Storage, len(profiles))
	for name, impl := range profiles {
		copied[name] = impl
	}
	return &RoutingStorage{primary: primary, profiles: copied, lookup: lookup}
}

func (r *RoutingStorage) Type() string {
	return "routing+" + r.primary.Type()
}

func (r *RoutingStorage) Health(ctx context.Context) bool {
	if !r.primary.Health(ctx) {
		return false
	}
	for _, impl := range r.profiles {
		if !impl.Health(ctx) {
			return false
		}
	}
	return true
}

func (r *RoutingStorage) Put(ctx context.Context, bucket, fnm string, binary []byte, tenantID ...string) error {
	return r.pick(bucket).Put(ctx, bucket, fnm, binary, tenantID...)
}

func (r *RoutingStorage) Get(ctx context.Context, bucket, fnm string, tenantID ...string) ([]byte, error) {
	return r.pick(bucket).Get(ctx, bucket, fnm, tenantID...)
}

func (r *RoutingStorage) Remove(ctx context.Context, bucket, fnm string, tenantID ...string) error {
	return r.pick(bucket).Remove(ctx, bucket, fnm, tenantID...)
}

func (r *RoutingStorage) ObjExist(ctx context.Context, bucket, fnm string, tenantID ...string) bool {
	return r.pick(bucket).ObjExist(ctx, bucket, fnm, tenantID...)
}

func (r *RoutingStorage) ObjectExists(ctx context.Context, bucket, fnm string) (bool, error) {
	return r.pick(bucket).ObjectExists(ctx, bucket, fnm)
}

func (r *RoutingStorage) ListObjects(ctx context.Context, bucket string, tenantID ...string) ([]string, error) {
	return r.pick(bucket).ListObjects(ctx, bucket, tenantID...)
}

func (r *RoutingStorage) GetPresignedURL(ctx context.Context, bucket, fnm string, expires time.Duration, tenantID ...string) (string, error) {
	return r.pick(bucket).GetPresignedURL(ctx, bucket, fnm, expires, tenantID...)
}

func (r *RoutingStorage) BucketExists(ctx context.Context, bucket string) bool {
	return r.pick(bucket).BucketExists(ctx, bucket)
}

func (r *RoutingStorage) BucketExistsWithError(ctx context.Context, bucket string) (bool, error) {
	return r.pick(bucket).BucketExistsWithError(ctx, bucket)
}

func (r *RoutingStorage) RemoveBucket(ctx context.Context, bucket string) error {
	return r.pick(bucket).RemoveBucket(ctx, bucket)
}

func (r *RoutingStorage) RemoveEmptyBucket(ctx context.Context, bucket string) error {
	return r.pick(bucket).RemoveEmptyBucket(ctx, bucket)
}

func (r *RoutingStorage) Copy(ctx context.Context, srcBucket, srcPath, destBucket, destPath string) bool {
	src := r.pick(srcBucket)
	dest := r.pick(destBucket)
	if src == dest {
		return src.Copy(ctx, srcBucket, srcPath, destBucket, destPath)
	}
	data, err := src.Get(ctx, srcBucket, srcPath)
	if err != nil {
		return false
	}
	return dest.Put(ctx, destBucket, destPath, data) == nil
}

func (r *RoutingStorage) Move(ctx context.Context, srcBucket, srcPath, destBucket, destPath string) bool {
	return moveWithRollback(ctx, srcBucket, srcPath, destBucket, destPath,
		func() bool { return r.ObjExist(ctx, srcBucket, srcPath) },
		func() bool { return r.Copy(ctx, srcBucket, srcPath, destBucket, destPath) },
		func(rctx context.Context) error { return r.Remove(rctx, srcBucket, srcPath) },
		func(rctx context.Context) error { return r.Remove(rctx, destBucket, destPath) },
	)
}

func (r *RoutingStorage) Close() error {
	var first error
	for _, impl := range r.profiles {
		if err := impl.Close(); err != nil && first == nil {
			first = err
		}
	}
	if err := r.primary.Close(); err != nil {
		return err
	}
	return first
}

// InvalidateBucket drops the cached profile for one bucket.
func (r *RoutingStorage) InvalidateBucket(bucket string) {
	r.cache.Delete(bucket)
}

func (r *RoutingStorage) pick(bucket string) Storage {
	name := r.profileName(bucket)
	if name == "" {
		return r.primary
	}
	if impl, ok := r.profiles[name]; ok && impl != nil {
		return impl
	}
	return r.primary
}

func (r *RoutingStorage) profileName(bucket string) string {
	if cached, ok := r.cache.Load(bucket); ok {
		if name, ok := cached.(string); ok {
			return name
		}
	}
	name := ""
	if r.lookup != nil {
		name = r.lookup(bucket)
	}
	r.cache.Store(bucket, name)
	return name
}

// CurrentRoutingStorage returns the routing backend when profiles are active.
func CurrentRoutingStorage() *RoutingStorage {
	impl := GetStorageFactory().GetStorage()
	routing, _ := impl.(*RoutingStorage)
	return routing
}

// InvalidateDatasetStorageProfile clears a cached dataset storage profile.
func InvalidateDatasetStorageProfile(datasetID string) {
	if routing := CurrentRoutingStorage(); routing != nil {
		routing.InvalidateBucket(datasetID)
	}
}
