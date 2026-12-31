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

// Package storage abstracts object storage behind the Storage interface.
//
// The package also resolves document blobs (blobs.go): a document addresses its
// bytes either as an object-storage key or as a locator on a source connector
// that reads the file in place.
//
// Layout: s3base.go holds the shared implementation for aws-sdk-go-v2
// backends (s3.go = AWS S3, oss.go = Aliyun OSS); storage_common.go holds
// the backend-agnostic retry/move helpers used by every backend including
// minio.go (minio-go SDK), gcs.go (Google SDK) and memory.go (test double).
//
// # Deliberately non-uniform path folding
//
// resolveBucketAndPath intentionally differs per backend. Historically,
// minio only inserted the logical bucket as a path segment in single-bucket
// mode, while s3 inserted it whenever a prefix was configured; this package
// preserves each backend's folding semantics so that pre-existing object
// keys continue to resolve. The table below is the contract; do not "unify"
// it.
//
//	                      | minio              | s3                  | oss                 | gcs
//	----------------------+--------------------+---------------------+---------------------+--------------------
//	bucket=="" prefix=="" | fnm                | fnm                 | fnm                 | fnm
//	bucket=="" prefix!="" | prefix/fnm         | prefix/bucket/fnm   | prefix/fnm          | fnm
//	bucket!="" prefix=="" | bucket/fnm         | bucket/fnm          | fnm                 | bucket/fnm
//	bucket!="" prefix!="" | prefix/bucket/fnm  | prefix/bucket/fnm   | prefix/fnm          | prefix/bucket/fnm
//
// The in-memory backend performs no folding at all.
//
// Consequences to be aware of:
//
//   - Switching STORAGE_ENGINE does not migrate existing object keys; the
//     same (bucket, fnm) argument resolves to different keys on different
//     backends. Treat the engine as fixed per deployment.
//   - In shared-bucket mode OSS cannot scope a removal to a logical bucket,
//     so ListObjects/RemoveBucket/RemoveEmptyBucket refuse rather than guess.
//
// # Deliberately non-uniform health checks
//
// MinioStorage.Health sends HEAD to the configured liveness path
// (minio.health_path, default /minio/health/live) and requires HTTP 200
// to confirm endpoint liveness without issuing S3 bucket requests. The
// s3Base health check uploads a probe object to
// <bucket or "health-check-bucket">/<prefix>/txtxtxtxt1. The difference is
// intentional: a write-based probe also verifies write permissions, but it
// requires them, so read-only credentials make MinIO-style and S3-style
// deployments report health differently. Callers must not treat a false from
// one engine as comparable to a false from the other.
package storage
