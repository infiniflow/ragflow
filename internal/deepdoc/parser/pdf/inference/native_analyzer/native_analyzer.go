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

//go:build cgo

// Package infnative provides an in-process DeepDoc DocAnalyzer backend.
//
// It wraps the ONNX Runtime inference library in the standalone native
// module (import path native) so the PDF parser can run DLA/TSR/OCR
// locally on CPU, with no Python service in the loop. It is the SOLE
// production DeepDoc backend: the external Python HTTP service (DEEPDOC_URL)
// has been removed entirely from both the production path and the test
// suite, so all DeepDoc regression tests now exercise this in-process
// backend directly.
//
// The package imports onnxruntime_go (cgo), so it is build-tag gated
// (cgo) and only the server binary built with that tag opts into it.
// The parser package itself stays free of the onnxruntime dependency for its
// unit-test build path.
package infnative

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"

	"go.uber.org/zap"

	"ragflow/internal/common"
	"ragflow/internal/deepdoc/native"
	tbl "ragflow/internal/deepdoc/parser/pdf/table"
	deepdoctype "ragflow/internal/deepdoc/parser/type"
)

// registeredModelDir is the model directory recorded by Register, used by
// Serving for startup diagnostics.
var registeredModelDir string

// NativeAnalyzer runs DeepDoc vision inference in-process. It satisfies
// doctype.DocAnalyzer, so the PDF parser consumes it through the exact same
// interface as other DocAnalyzer backends.
// DefaultDropScore (0.5) is the confidence threshold below which OCRRecognize
// blanks recognized text while preserving the real score.
const DefaultDropScore = 0.5

type NativeAnalyzer struct {
	modelDir  string
	dropScore float64
	// table is the table builder this analyzer exposes via Table(). It is
	// injected at construction: the in-process backend gets the OSS 6-class
	// builder bound to this analyzer, while the page service injects the V/H
	// 2-class builder bound to its own 2-class TSR source. Keeping the builder
	// on the analyzer makes DocAnalyzer.Table() the single builder entry point.
	table deepdoctype.TableBuilder
}

var _ deepdoctype.DocAnalyzer = (*NativeAnalyzer)(nil)

// NewAnalyzer builds a NativeAnalyzer after verifying ONNX Runtime is
// initialized and every required model file exists. It returns an error when
// the in-process backend cannot serve, letting the caller (the registration
// factory) fall back to the empty analyzer instead of panicking on an
// uninitialized ONNX environment. dropScore is the confidence threshold below
// which recognized text is blanked (see DefaultDropScore).
func NewAnalyzer(modelDir string, dropScore float64) (*NativeAnalyzer, error) {
	if !native.Initialized() {
		return nil, fmt.Errorf("deepdoc native: onnxruntime not initialized")
	}
	if !common.HasModelFiles(modelDir) {
		return nil, fmt.Errorf("deepdoc native: missing required model files in %s", modelDir)
	}
	a := &NativeAnalyzer{modelDir: modelDir, dropScore: dropScore}
	a.table = tbl.NewDeepDocTableBuilder(a)
	if tableBuilder == TableBuilderLynxTSR {
		a.table = tbl.NewLynxTSRTableBuilder(a, a.table)
	}
	return a, nil
}

// The table builders the deepdoc.table_builder setting can name.
const (
	TableBuilderDeepDoc = "deepdoc" // the default: DeepDoc's own detection model
	TableBuilderLynxTSR = "lynxtsr" // LynxTSR, whose model files are installed separately
)

// tableBuilder is set once at startup, before any analyzer is built.
var tableBuilder = TableBuilderDeepDoc

// SelectTableBuilder chooses the table builder of every analyzer built after
// it. An empty name means the default, and so does an unknown one, with a
// warning. It fails when the chosen model's files are missing.
func SelectTableBuilder(name, modelDir string) error {
	switch name {
	case TableBuilderLynxTSR:
		for _, file := range []string{native.LynxTSRSplitterFile, native.LynxTSRMergerFile} {
			info, err := os.Stat(filepath.Join(modelDir, file))
			if err != nil {
				return fmt.Errorf("table builder %q: %w (deps/download_deps.py --lynxtsr downloads its model files)", name, err)
			}
			if !info.Mode().IsRegular() {
				return fmt.Errorf("table builder %q: %s is not a file", name, filepath.Join(modelDir, file))
			}
		}
		tableBuilder = TableBuilderLynxTSR
		return nil
	case "", TableBuilderDeepDoc:
	default:
		common.Warn("unknown deepdoc.table_builder, using the default",
			zap.String("table_builder", name), zap.String("default", TableBuilderDeepDoc))
	}
	tableBuilder = TableBuilderDeepDoc
	return nil
}

// NewAnalyzerWithTable builds a NativeAnalyzer with an injected table builder.
// The builder is constructed by the caller and captures whatever TSR source it
// needs (e.g. a 2-class source for the page service); it is stored on the
// analyzer so Table() returns it. This avoids a new analyzer struct while
// letting different deployments expose different table capability.
func NewAnalyzerWithTable(modelDir string, dropScore float64, table deepdoctype.TableBuilder) (*NativeAnalyzer, error) {
	a, err := NewAnalyzer(modelDir, dropScore)
	if err != nil {
		return nil, err
	}
	a.table = table
	return a, nil
}

// Register wires this backend into the parser as the local in-process
// backend. Call it once at process start (the server binary) after resolving
// modelDir/dropScore. This fork links ONNX Runtime
// statically (libonnxruntime.a), so native.InitORT always resolves ORT from
// the running binary itself via dlopen(NULL) — no external libonnxruntime.so
// is required. InitORT is a sync.Once, so re-entry (e.g. tests calling it
// directly) is a no-op. dropScore is the confidence threshold used by
// OCRRecognize to blank low-confidence text (see DefaultDropScore). The
// factory returns false when the backend cannot serve, so the parser degrades
// to the empty analyzer rather than crashing.
func Register(modelDir string, dropScore float64) error {
	registeredModelDir = modelDir
	if err := native.InitORT(); err != nil {
		return fmt.Errorf("deepdoc native: init onnxruntime: %w", err)
	}
	// Load the CUDA EP plugin (no-op on CPU). Must happen after InitORT and
	// before any model session is created; fail fast if a GPU was requested but
	// the plugin .so is missing.
	if err := native.RegisterExecutionProvider(); err != nil {
		return fmt.Errorf("deepdoc native: register execution provider: %w", err)
	}
	deepdoctype.SetNativeDocAnalyzerFactory(nativeAnalyzerFactory(modelDir, dropScore))
	return nil
}

// nativeInferenceAllowed is the deployment-policy gate for in-process
// inference. It is evaluated on every factory call (before any model session
// is created) so a runtime license change is honored immediately. The default
// allows inference; a deployment policy may override it at init time.
// to refuse when the deployment disables in-memory inference.
var nativeInferenceAllowed = func() bool { return true }

// nativeNewAnalyzer constructs the in-process analyzer. It is a variable so
// the gate policy can be unit-tested with a stub constructor — without calling
// native.InitORT, which is process-global and irreversible and would break
// integration tests that verify behavior before ORT initialization.
var nativeNewAnalyzer = func(modelDir string, dropScore float64) (deepdoctype.DocAnalyzer, error) {
	a, err := NewAnalyzer(modelDir, dropScore)
	if err != nil {
		return nil, err
	}
	return a, nil
}

// nativeAnalyzerFactory builds the in-process DocAnalyzer factory closure. It
// is split out from Register so the deployment gate can be unit-tested without
// ONNX Runtime or a real server startup.
func nativeAnalyzerFactory(modelDir string, dropScore float64) func() (deepdoctype.DocAnalyzer, bool) {
	return func() (deepdoctype.DocAnalyzer, bool) {
		if !nativeInferenceAllowed() {
			return nil, false
		}
		a, err := nativeNewAnalyzer(modelDir, dropScore)
		if err != nil {
			return nil, false
		}
		return a, true
	}
}

// canServe reports whether the backend can serve from modelDir: ONNX Runtime
// is initialized and every required model file is present. Serving and
// NativeAnalyzer.Health share this exact check; they differ only in which
// model directory they probe (the process-registered one vs the instance's).
func canServe(modelDir string) bool {
	if !native.Initialized() {
		return false
	}
	return common.HasModelFiles(modelDir)
}

// Serving reports whether the backend can currently serve from the
// process-registered model directory. It is the startup hard-abort gate, so it
// also requires the DocAnalyzer factory to have been registered: an execution-
// provider/plugin registration failure can return from Register before the
// factory is installed, and that must not be mistaken for a healthy backend.
// Health keeps the ORT+models-only semantics via canServe.
func Serving() bool {
	return canServe(registeredModelDir) && deepdoctype.NativeDocAnalyzerFactory != nil
}

// DLA runs layout detection on a page image.
func (a *NativeAnalyzer) DLA(ctx context.Context, img image.Image) ([]deepdoctype.DLARegion, error) {
	ni, err := native.FromImage(img)
	if err != nil {
		return nil, err
	}
	res, err := native.RunDLA(ctx, a.modelDir, ni)
	if err != nil {
		return nil, err
	}
	labels := deepdoctype.DefaultDLALabels()
	out := make([]deepdoctype.DLARegion, 0, len(res.Boxes))
	// Clamp coordinates into the source image bounds [0, W] x [0, H] so
	// downstream consumers never see out-of-bounds postprocess values.
	for _, b := range res.ClampBoxes() {
		label := ""
		if b.Class >= 0 && int(b.Class) < len(labels) {
			label = labels[b.Class]
		}
		out = append(out, deepdoctype.DLARegion{
			X0: float64(b.X0), Y0: float64(b.Y0),
			X1: float64(b.X1), Y1: float64(b.Y1),
			Label:      label,
			Confidence: float64(b.Score),
		})
	}
	return out, nil
}

// Table returns the table builder bound to this in-process analyzer. The
// analyzer retains its TSR method, satisfying the builder's narrow tsrClient.
func (a *NativeAnalyzer) Table() deepdoctype.TableBuilder {
	return a.table
}

// TSR recognises table structure from a cropped image.
func (a *NativeAnalyzer) TSR(ctx context.Context, img image.Image) ([]deepdoctype.TSRCell, error) {
	ni, err := native.FromImage(img)
	if err != nil {
		return nil, err
	}
	res, err := native.RunTSR(ctx, a.modelDir, ni)
	if err != nil {
		return nil, err
	}
	return tsrCells(res), nil
}

// TableGrid reads the structure of a cropped table image with LynxTSR.
func (a *NativeAnalyzer) TableGrid(ctx context.Context, img image.Image) (tbl.StructureGrid, error) {
	ni, err := native.FromImage(img)
	if err != nil {
		return tbl.StructureGrid{}, err
	}
	res, err := native.RunLynxTSR(ctx, a.modelDir, ni)
	if err != nil {
		return tbl.StructureGrid{}, err
	}
	grid := tbl.StructureGrid{RowEdges: res.RowEdges, ColEdges: res.ColEdges, Cells: make([]tbl.StructureCell, len(res.Cells))}
	for i, c := range res.Cells {
		grid.Cells[i] = tbl.StructureCell(c)
	}
	return grid, nil
}

// OCRDetect detects text regions (quad boxes) in a cropped image.
func (a *NativeAnalyzer) OCRDetect(ctx context.Context, img image.Image) ([]deepdoctype.OCRBox, error) {
	ni, err := native.FromImage(img)
	if err != nil {
		return nil, err
	}
	res, err := native.RunDet(ctx, a.modelDir, ni)
	if err != nil {
		return nil, err
	}
	out := make([]deepdoctype.OCRBox, 0, len(res.Boxes))
	for _, b := range res.Boxes {
		out = append(out, deepdoctype.OCRBox{
			X0: float64(b.Pts[0][0]), Y0: float64(b.Pts[0][1]),
			X1: float64(b.Pts[1][0]), Y1: float64(b.Pts[1][1]),
			X2: float64(b.Pts[2][0]), Y2: float64(b.Pts[2][1]),
			X3: float64(b.Pts[3][0]), Y3: float64(b.Pts[3][1]),
		})
	}
	return out, nil
}

// OCRRecognize recognizes text in a cropped image region.
func (a *NativeAnalyzer) OCRRecognize(ctx context.Context, img image.Image) ([]deepdoctype.OCRText, error) {
	ni, err := native.FromImage(img)
	if err != nil {
		return nil, err
	}
	res, err := native.RunOCRRec(ctx, a.modelDir, ni)
	if err != nil {
		return nil, err
	}
	// Mirror the Python inference service contract: blank text whose score is
	// below drop_score but preserve the real confidence, so callers consume an
	// identical OCRText regardless of which backend produced it.
	if float64(res.Score) < a.dropScore {
		return []deepdoctype.OCRText{{Text: "", Confidence: float64(res.Score)}}, nil
	}
	return []deepdoctype.OCRText{{Text: res.Text, Confidence: float64(res.Score)}}, nil
}

// OCRRecognizeBatch recognizes text in a batch of cropped image regions with
// a SINGLE ONNX Run, mirroring deepdoc's TextRecognizer.__call__ over a page's
// lines. It is the batched analogue of OCRRecognize: the recognizer under the
// hood concatenates every crop's preprocessed blob into one {N,3,48,imgW}
// tensor and runs the model once, which is numerically identical to calling
// OCRRecognize per crop (each line sees the same shared batch width) but
// amortizes N forward passes into one. The drop_score contract is applied
// per line, so callers consume an identical []OCRText per crop regardless of
// whether batching was used.
//
// A degenerate batch (len(imgs) <= 1) falls back to the single-crop path so
// callers get the exact same result as OCRRecognize (no batch-width widening).
// This is the production fast path the caller opts into by implementing
// batchRecognizer — strictly more efficient than N sequential OCRRecognize
// calls and numerically identical.
func (a *NativeAnalyzer) OCRRecognizeBatch(ctx context.Context, imgs []image.Image) ([][]deepdoctype.OCRText, error) {
	n := len(imgs)
	if n == 0 {
		return nil, nil
	}
	if n == 1 {
		res, err := a.OCRRecognize(ctx, imgs[0])
		if err != nil {
			return nil, err
		}
		return [][]deepdoctype.OCRText{res}, nil
	}
	nis, err := native.FromImages(imgs)
	if err != nil {
		return nil, err
	}
	recs, err := native.RunOCRRecBatchReal(ctx, a.modelDir, nis)
	if err != nil {
		return nil, err
	}
	out := make([][]deepdoctype.OCRText, n)
	for i, r := range recs {
		if float64(r.Score) < a.dropScore {
			out[i] = []deepdoctype.OCRText{{Text: "", Confidence: float64(r.Score)}}
			continue
		}
		out[i] = []deepdoctype.OCRText{{Text: r.Text, Confidence: float64(r.Score)}}
	}
	return out, nil
}

// Health reports whether the backend can serve from this analyzer's model
// directory: ONNX Runtime is initialized and every required model file is
// present. It delegates to canServe.
func (a *NativeAnalyzer) Health() bool {
	return canServe(a.modelDir)
}
