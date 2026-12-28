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
	"fmt"
	"strings"
	"sync"
	"time"
)

// BucketProfileLookup returns the storage profile name for a bucket.
// Dataset ids are buckets. An empty result uses the default backend.
// A lookup error must fail the storage operation instead of selecting primary.
type BucketProfileLookup func(ctx context.Context, bucket string) (string, error)

// RoutingStorage sends each bucket to a named profile backend or to primary.
type RoutingStorage struct {
	primary  Storage
	profiles map[string]Storage
	lookup   BucketProfileLookup
	pinMu    sync.Mutex
	pins     map[string]bucketPin
}

type bucketPin struct {
	profile string
	refs    int
}

// NewRoutingStorage wraps primary with optional named profile backends.
func NewRoutingStorage(primary Storage, profiles map[string]Storage, lookup BucketProfileLookup) *RoutingStorage {
	copied := make(map[string]Storage, len(profiles))
	for name, impl := range profiles {
		copied[name] = impl
	}
	return &RoutingStorage{primary: primary, profiles: copied, lookup: lookup, pins: map[string]bucketPin{}}
}

func (r *RoutingStorage) Type() string {
	return r.primary.Type()
}

func (r *RoutingStorage) Health(ctx context.Context) bool {
	return r.primary.Health(ctx)
}

func (r *RoutingStorage) Put(ctx context.Context, bucket, fnm string, binary []byte, tenantID ...string) error {
	impl, err := r.pick(ctx, bucket)
	if err != nil {
		return err
	}
	return impl.Put(ctx, bucket, fnm, binary, tenantID...)
}

func (r *RoutingStorage) Get(ctx context.Context, bucket, fnm string, tenantID ...string) ([]byte, error) {
	impl, err := r.pick(ctx, bucket)
	if err != nil {
		return nil, err
	}
	return impl.Get(ctx, bucket, fnm, tenantID...)
}

func (r *RoutingStorage) Remove(ctx context.Context, bucket, fnm string, tenantID ...string) error {
	impl, err := r.pick(ctx, bucket)
	if err != nil {
		return err
	}
	return impl.Remove(ctx, bucket, fnm, tenantID...)
}

func (r *RoutingStorage) ObjExist(ctx context.Context, bucket, fnm string, tenantID ...string) bool {
	impl, err := r.pick(ctx, bucket)
	if err != nil {
		return false
	}
	return impl.ObjExist(ctx, bucket, fnm, tenantID...)
}

func (r *RoutingStorage) ObjectExists(ctx context.Context, bucket, fnm string) (bool, error) {
	impl, err := r.pick(ctx, bucket)
	if err != nil {
		return false, err
	}
	return impl.ObjectExists(ctx, bucket, fnm)
}

func (r *RoutingStorage) ListObjects(ctx context.Context, bucket string, tenantID ...string) ([]string, error) {
	impl, err := r.pick(ctx, bucket)
	if err != nil {
		return nil, err
	}
	return impl.ListObjects(ctx, bucket, tenantID...)
}

func (r *RoutingStorage) GetPresignedURL(ctx context.Context, bucket, fnm string, expires time.Duration, tenantID ...string) (string, error) {
	impl, err := r.pick(ctx, bucket)
	if err != nil {
		return "", err
	}
	return impl.GetPresignedURL(ctx, bucket, fnm, expires, tenantID...)
}

func (r *RoutingStorage) BucketExists(ctx context.Context, bucket string) bool {
	impl, err := r.pick(ctx, bucket)
	if err != nil {
		return false
	}
	return impl.BucketExists(ctx, bucket)
}

func (r *RoutingStorage) BucketExistsWithError(ctx context.Context, bucket string) (bool, error) {
	impl, err := r.pick(ctx, bucket)
	if err != nil {
		return false, err
	}
	return impl.BucketExistsWithError(ctx, bucket)
}

func (r *RoutingStorage) RemoveBucket(ctx context.Context, bucket string) error {
	impl, err := r.pick(ctx, bucket)
	if err != nil {
		return err
	}
	return impl.RemoveBucket(ctx, bucket)
}

func (r *RoutingStorage) RemoveEmptyBucket(ctx context.Context, bucket string) error {
	impl, err := r.pick(ctx, bucket)
	if err != nil {
		return err
	}
	return impl.RemoveEmptyBucket(ctx, bucket)
}

func (r *RoutingStorage) Copy(ctx context.Context, srcBucket, srcPath, destBucket, destPath string) bool {
	src, err := r.pick(ctx, srcBucket)
	if err != nil {
		return false
	}
	dest, err := r.pick(ctx, destBucket)
	if err != nil {
		return false
	}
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

func (r *RoutingStorage) removeMany(ctx context.Context, bucket string, keys []string) error {
	impl, err := r.pick(ctx, bucket)
	if err != nil {
		return err
	}
	return RemoveMany(ctx, impl, bucket, keys)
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

// PinBucket keeps cleanup on the backend that owned the dataset before its row
// was deleted. The pin lasts until UnpinBucket.
func (r *RoutingStorage) PinBucket(bucket, profile string) {
	bucket = strings.TrimSpace(bucket)
	r.pinMu.Lock()
	defer r.pinMu.Unlock()
	pin := r.pins[bucket]
	pin.profile = strings.TrimSpace(profile)
	pin.refs++
	r.pins[bucket] = pin
}

// UnpinBucket drops one cleanup pin. The route stays pinned until every owner
// has released it.
func (r *RoutingStorage) UnpinBucket(bucket string) {
	bucket = strings.TrimSpace(bucket)
	r.pinMu.Lock()
	defer r.pinMu.Unlock()
	pin, ok := r.pins[bucket]
	if !ok {
		return
	}
	pin.refs--
	if pin.refs <= 0 {
		delete(r.pins, bucket)
		return
	}
	r.pins[bucket] = pin
}

// InvalidateBucket is retained for callers that previously cleared a cache.
// Routing now resolves the profile on every operation.
func (r *RoutingStorage) InvalidateBucket(bucket string) {
	_ = bucket
}

func (r *RoutingStorage) pick(ctx context.Context, bucket string) (Storage, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	name := ""
	r.pinMu.Lock()
	pin, pinned := r.pins[strings.TrimSpace(bucket)]
	r.pinMu.Unlock()
	if pinned {
		name = pin.profile
	} else if r.lookup != nil {
		resolved, err := r.lookup(ctx, bucket)
		if err != nil {
			return nil, err
		}
		name = strings.TrimSpace(resolved)
	}
	if name == "" {
		return r.primary, nil
	}
	if impl, ok := r.profiles[name]; ok && impl != nil {
		return impl, nil
	}
	return nil, fmt.Errorf("storage profile %q is not available", name)
}

// CurrentRoutingStorage returns the routing backend when profiles are active.
func CurrentRoutingStorage() *RoutingStorage {
	impl := GetStorageFactory().GetStorage()
	routing, _ := impl.(*RoutingStorage)
	return routing
}

// InvalidateDatasetStorageProfile is kept for update callers. Lookups are no
// longer cached, so the next operation reads the current profile.
func InvalidateDatasetStorageProfile(datasetID string) {
	_ = datasetID
}

// StorageForProfile returns the backend that owns profile. Uploads keep this
// handle for staging and rollback so a later route change cannot retarget them.
func StorageForProfile(profile string) (Storage, error) {
	impl := GetStorageFactory().GetStorage()
	if impl == nil {
		return nil, fmt.Errorf("storage not initialized")
	}
	routing, ok := impl.(*RoutingStorage)
	if !ok {
		return impl, nil
	}
	return routing.backendForProfile(profile)
}

func (r *RoutingStorage) backendForProfile(profile string) (Storage, error) {
	name := strings.TrimSpace(profile)
	if name == "" {
		return r.primary, nil
	}
	if impl, ok := r.profiles[name]; ok && impl != nil {
		return impl, nil
	}
	return nil, fmt.Errorf("storage profile %q is not available", name)
}

// PinDatasetStorageProfile pins cleanup to the profile captured before delete.
func PinDatasetStorageProfile(datasetID, profile string) {
	if routing := CurrentRoutingStorage(); routing != nil {
		routing.PinBucket(datasetID, profile)
	}
}

// UnpinDatasetStorageProfile releases a cleanup pin.
func UnpinDatasetStorageProfile(datasetID string) {
	if routing := CurrentRoutingStorage(); routing != nil {
		routing.UnpinBucket(datasetID)
	}
}
