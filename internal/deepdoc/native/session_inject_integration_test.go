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

//go:build cgo && integration

package native

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func injectedDLA(ctx context.Context, modelDir string, img *Image) (DLAResult, error) {
	shape := []int64{1, 3, dlaInputSize, dlaInputSize}
	sess, release, err := getModelSession(ctx, dlaSessions, filepath.Join(modelDir, modelFileLayout), "images", shape, "output0")
	if err != nil {
		return DLAResult{}, err
	}
	defer release()
	return RunDLAWithSession(ctx, sess, img)
}

func TestRunDLAWithSessionMatchesPool(t *testing.T) {
	skipIfNoModels(t)
	modelDir := os.Getenv("MODEL_DIR")
	img, err := Decode(filepath.Join("testdata", "page0.png"))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	pool, err := RunDLA(t.Context(), modelDir, img)
	if err != nil {
		t.Fatalf("RunDLA: %v", err)
	}
	inj, err := injectedDLA(t.Context(), modelDir, img)
	if err != nil {
		t.Fatalf("RunDLAWithSession: %v", err)
	}
	if !reflect.DeepEqual(pool, inj) {
		t.Fatalf("injected DLA diverges from pool path")
	}
}

func TestRunDetWithSessionMatchesPool(t *testing.T) {
	skipIfNoModels(t)
	modelDir := os.Getenv("MODEL_DIR")
	img, err := Decode(filepath.Join("testdata", "page0.png"))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	pool, err := RunDet(t.Context(), modelDir, img)
	if err != nil {
		t.Fatalf("RunDet: %v", err)
	}
	ctx := t.Context()
	sess, release, err := getDetSession(ctx, filepath.Join(modelDir, modelFileDet))
	if err != nil {
		t.Fatalf("getDetSession: %v", err)
	}
	defer release()
	inj, err := RunDetWithSession(ctx, sess, img)
	if err != nil {
		t.Fatalf("RunDetWithSession: %v", err)
	}
	if !reflect.DeepEqual(pool, inj) {
		t.Fatalf("injected det diverges from pool path")
	}
}

func TestRunOCRRecBatchWithSessionMatchesPool(t *testing.T) {
	skipIfNoModels(t)
	modelDir := os.Getenv("MODEL_DIR")
	var imgs []*Image
	for _, stem := range ocrRecLines[:2] {
		img, err := Decode(filepath.Join("testdata", stem+".png"))
		if err != nil {
			t.Fatalf("decode %s: %v", stem, err)
		}
		imgs = append(imgs, img)
	}
	ctx := t.Context()
	pool, err := RunOCRRecBatchReal(ctx, modelDir, imgs)
	if err != nil {
		t.Fatalf("RunOCRRecBatchReal: %v", err)
	}
	chars, err := LoadCharDict(filepath.Join(modelDir, "ocr.res"))
	if err != nil {
		t.Fatalf("LoadCharDict: %v", err)
	}
	sess, release, err := getRecSession(ctx, filepath.Join(modelDir, modelFileRec), "x", "softmax_11.tmp_0")
	if err != nil {
		t.Fatalf("getRecSession: %v", err)
	}
	defer release()
	inj, err := RunOCRRecBatchRealWithSession(ctx, sess, chars, imgs)
	if err != nil {
		t.Fatalf("RunOCRRecBatchRealWithSession: %v", err)
	}
	if !reflect.DeepEqual(pool, inj) {
		t.Fatalf("injected ocr-rec diverges from pool path")
	}
}
