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
	"crypto/md5"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/minio/minio-go/v7"
	minCredentials "github.com/minio/minio-go/v7/pkg/credentials"
)

func makePrefixedKeys(prefix string, count int) []string {
	keys := make([]string, count)
	for i := range keys {
		keys[i] = fmt.Sprintf("%s-%d", prefix, i)
	}
	return keys
}

func newMinioTestStorage(t *testing.T, rt http.RoundTripper) *MinioStorage {
	t.Helper()
	client, err := minio.New("minio.test:9000", &minio.Options{
		Creds:        minCredentials.NewStaticV4("access", "secret", ""),
		Secure:       false,
		Region:       "us-east-1",
		BucketLookup: minio.BucketLookupPath,
		Transport:    rt,
	})
	if err != nil {
		t.Fatalf("minio.New: %v", err)
	}
	return &MinioStorage{client: client}
}

func readBatchDeleteRequest(req *http.Request, requests, deletedKeys *atomic.Int32) ([]byte, error) {
	if req.Method != http.MethodPost || !strings.Contains(req.URL.RawQuery, "delete") {
		return nil, fmt.Errorf("unexpected request %s %s", req.Method, req.URL.String())
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	requests.Add(1)
	deletedKeys.Add(int32(strings.Count(string(body), "<Key>")))
	return body, nil
}

func assertBatchedRemoveMany(t *testing.T, store Storage, prefix string, requests, deletedKeys *atomic.Int32) {
	t.Helper()
	if err := RemoveMany(t.Context(), store, "kb-1", makePrefixedKeys(prefix, 1005)); err != nil {
		t.Fatalf("RemoveMany: %v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("batch delete requests = %d, want 2 (1000 + 5)", got)
	}
	if got := deletedKeys.Load(); got != 1005 {
		t.Fatalf("deleted keys = %d, want 1005", got)
	}
}

func TestRemoveManyConcurrentDeduplicatesAndDeletes(t *testing.T) {
	store := NewMemoryStorage()
	ctx := t.Context()
	seeded := makePrefixedKeys("img", 32)
	for _, key := range seeded {
		if err := store.Put(ctx, "kb-1", key, []byte("png")); err != nil {
			t.Fatalf("seed %s: %v", key, err)
		}
	}
	keys := append([]string{"", seeded[0], seeded[0]}, seeded...)

	if err := RemoveMany(ctx, store, "kb-1", keys); err != nil {
		t.Fatalf("RemoveMany: %v", err)
	}
	for _, key := range seeded {
		if store.ObjExist(ctx, "kb-1", key) {
			t.Fatalf("%s still exists after RemoveMany", key)
		}
	}
}

type failingRemoveStorage struct {
	Storage
	failKey string
	calls   atomic.Int32
}

func (f *failingRemoveStorage) Remove(ctx context.Context, bucket, fnm string, tenantID ...string) error {
	f.calls.Add(1)
	if fnm == f.failKey {
		return errors.New("boom")
	}
	return f.Storage.Remove(ctx, bucket, fnm, tenantID...)
}

func TestRemoveManyConcurrentSurfacesError(t *testing.T) {
	store := &failingRemoveStorage{Storage: NewMemoryStorage(), failKey: "bad"}
	err := RemoveMany(t.Context(), store, "kb-1", []string{"a", "bad", "b"})
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("RemoveMany error = %v, want boom", err)
	}
}

func TestS3StorageRemoveManyBatchesDeleteObjects(t *testing.T) {
	var requests, deletedKeys atomic.Int32
	store := newS3TestStorage("us-east-1", func(req *http.Request) (*http.Response, error) {
		body, err := readBatchDeleteRequest(req, &requests, &deletedKeys)
		if err != nil {
			return nil, err
		}
		md5Sum := md5.Sum(body)
		if got, want := req.Header.Get("Content-MD5"), base64.StdEncoding.EncodeToString(md5Sum[:]); got != want {
			return nil, fmt.Errorf("Content-MD5 = %q, want %q", got, want)
		}
		if !strings.Contains(req.Header.Get("Authorization"), "content-md5") {
			return nil, fmt.Errorf("Content-MD5 not included in Authorization header")
		}
		return s3Response(200, `<DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></DeleteResult>`), nil
	})
	assertBatchedRemoveMany(t, store, "k", &requests, &deletedKeys)
}

func TestS3StorageRemoveManySurfacesNonMissingErrors(t *testing.T) {
	store := newS3TestStorage("us-east-1", func(*http.Request) (*http.Response, error) {
		return s3Response(200, `<DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Error><Key>k-1</Key><Code>NoSuchKey</Code><Message>missing</Message></Error><Error><Key>k-2</Key><Code>AccessDenied</Code><Message>denied</Message></Error></DeleteResult>`), nil
	})

	err := RemoveMany(t.Context(), store, "kb-1", []string{"k-1", "k-2"})
	if err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("RemoveMany error = %v, want AccessDenied", err)
	}
}

func TestMinioStorageObjExistDoesSingleStatRequest(t *testing.T) {
	var requests atomic.Int32
	var paths []string
	store := newMinioTestStorage(t, s3RoundTripper(func(req *http.Request) (*http.Response, error) {
		requests.Add(1)
		paths = append(paths, req.Method+" "+req.URL.Path)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header: http.Header{
				"Content-Length": []string{"4"},
				"ETag":           []string{`"deadbeef"`},
				"Last-Modified":  []string{"Fri, 25 Dec 2026 00:00:00 GMT"},
			},
			Body: io.NopCloser(strings.NewReader("")),
		}, nil
	}))
	if !store.ObjExist(t.Context(), "kb-1", "img-1") {
		t.Fatalf("ObjExist = false, want true (requests: %v)", paths)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("ObjExist made %d requests (%v), want 1 (StatObject only, no BucketExists)", got, paths)
	}
}

func TestMinioStorageRemoveManyBatchesRemoveObjects(t *testing.T) {
	var requests, deletedKeys atomic.Int32
	store := newMinioTestStorage(t, s3RoundTripper(func(req *http.Request) (*http.Response, error) {
		if _, err := readBatchDeleteRequest(req, &requests, &deletedKeys); err != nil {
			return nil, err
		}
		resp := s3Response(http.StatusOK, `<DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></DeleteResult>`)
		resp.Header.Set("Content-Type", "application/xml")
		return resp, nil
	}))
	assertBatchedRemoveMany(t, store, "img", &requests, &deletedKeys)
}
