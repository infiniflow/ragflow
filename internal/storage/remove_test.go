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

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/minio/minio-go/v7"
	minCredentials "github.com/minio/minio-go/v7/pkg/credentials"
)

func TestRemoveManyConcurrentDeduplicatesAndDeletes(t *testing.T) {
	store := NewMemoryStorage()
	ctx := t.Context()
	for i := 0; i < 32; i++ {
		if err := store.Put(ctx, "kb-1", fmt.Sprintf("img-%d", i), []byte("png")); err != nil {
			t.Fatalf("seed img-%d: %v", i, err)
		}
	}
	keys := make([]string, 0, 40)
	keys = append(keys, "", "img-0", "img-0")
	for i := 0; i < 32; i++ {
		keys = append(keys, fmt.Sprintf("img-%d", i))
	}

	if err := RemoveMany(ctx, store, "kb-1", keys); err != nil {
		t.Fatalf("RemoveMany: %v", err)
	}
	for i := 0; i < 32; i++ {
		if store.ObjExist(ctx, "kb-1", fmt.Sprintf("img-%d", i)) {
			t.Fatalf("img-%d still exists after RemoveMany", i)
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
	var requests atomic.Int32
	var deletedKeys atomic.Int32
	handler := s3RoundTripper(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost || !strings.Contains(req.URL.RawQuery, "delete") {
			return nil, fmt.Errorf("unexpected request %s %s", req.Method, req.URL.String())
		}
		body, _ := io.ReadAll(req.Body)
		md5Sum := md5.Sum(body)
		if got, want := req.Header.Get("Content-MD5"), base64.StdEncoding.EncodeToString(md5Sum[:]); got != want {
			return nil, fmt.Errorf("Content-MD5 = %q, want %q", got, want)
		}
		if !strings.Contains(req.Header.Get("Authorization"), "content-md5") {
			return nil, fmt.Errorf("Content-MD5 not included in Authorization header")
		}
		requests.Add(1)
		deletedKeys.Add(int32(strings.Count(string(body), "<Key>")))
		return s3Response(200, `<DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></DeleteResult>`), nil
	})
	client := s3.NewFromConfig(aws.Config{
		Region:      "us-east-1",
		Credentials: aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider("access", "secret", "")),
		HTTPClient:  &http.Client{Transport: handler},
	}, func(options *s3.Options) {
		options.BaseEndpoint = aws.String("https://s3.test")
		options.UsePathStyle = true
		options.RetryMaxAttempts = 1
	})
	store := &S3Storage{client: client}
	store.s3Base = s3Base{
		client:   func() *s3.Client { return store.client },
		typeName: "s3",
		resolve:  store.resolveBucketAndPath,
	}

	keys := make([]string, 1005)
	for i := range keys {
		keys[i] = fmt.Sprintf("k-%d", i)
	}
	if err := RemoveMany(t.Context(), store, "kb-1", keys); err != nil {
		t.Fatalf("RemoveMany: %v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("DeleteObjects requests = %d, want 2 (1000 + 5)", got)
	}
	if got := deletedKeys.Load(); got != 1005 {
		t.Fatalf("deleted keys = %d, want 1005", got)
	}
}

func TestS3StorageRemoveManySurfacesNonMissingErrors(t *testing.T) {
	handler := s3RoundTripper(func(req *http.Request) (*http.Response, error) {
		return s3Response(200, `<DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Error><Key>k-1</Key><Code>NoSuchKey</Code><Message>missing</Message></Error><Error><Key>k-2</Key><Code>AccessDenied</Code><Message>denied</Message></Error></DeleteResult>`), nil
	})
	client := s3.NewFromConfig(aws.Config{
		Region:      "us-east-1",
		Credentials: aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider("access", "secret", "")),
		HTTPClient:  &http.Client{Transport: handler},
	}, func(options *s3.Options) {
		options.BaseEndpoint = aws.String("https://s3.test")
		options.UsePathStyle = true
		options.RetryMaxAttempts = 1
	})
	store := &S3Storage{client: client}
	store.s3Base = s3Base{
		client:   func() *s3.Client { return store.client },
		typeName: "s3",
		resolve:  store.resolveBucketAndPath,
	}

	err := RemoveMany(t.Context(), store, "kb-1", []string{"k-1", "k-2"})
	if err == nil || !strings.Contains(err.Error(), "AccessDenied") {
		t.Fatalf("RemoveMany error = %v, want AccessDenied", err)
	}
}

func TestMinioStorageObjExistDoesSingleStatRequest(t *testing.T) {
	var requests atomic.Int32
	var paths []string
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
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
	})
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
	store := &MinioStorage{client: client}
	if !store.ObjExist(t.Context(), "kb-1", "img-1") {
		t.Fatalf("ObjExist = false, want true (requests: %v)", paths)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("ObjExist made %d requests (%v), want 1 (StatObject only, no BucketExists)", got, paths)
	}
}

func TestMinioStorageRemoveManyBatchesRemoveObjects(t *testing.T) {
	var requests atomic.Int32
	var deletedKeys atomic.Int32
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost || !strings.Contains(req.URL.RawQuery, "delete") {
			return nil, fmt.Errorf("unexpected request %s %s", req.Method, req.URL.String())
		}
		body, _ := io.ReadAll(req.Body)
		requests.Add(1)
		deletedKeys.Add(int32(strings.Count(string(body), "<Key>")))
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/xml"}},
			Body:       io.NopCloser(strings.NewReader(`<DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></DeleteResult>`)),
		}, nil
	})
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
	store := &MinioStorage{client: client}
	keys := make([]string, 1005)
	for i := range keys {
		keys[i] = fmt.Sprintf("img-%d", i)
	}
	if err := RemoveMany(t.Context(), store, "kb-1", keys); err != nil {
		t.Fatalf("RemoveMany: %v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("RemoveObjects requests = %d, want 2 (1000 + 5)", got)
	}
	if got := deletedKeys.Load(); got != 1005 {
		t.Fatalf("deleted keys = %d, want 1005", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}
