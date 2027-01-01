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

package doctype

import (
	"context"
	"image"
)

// TableRotation carries the result of the page-level (OCR-based) table
// orientation decision. Rotation correction itself stays in the page
// orchestrator so the TableBuilder stays OCR-free; the builder receives only
// this geometry metadata and applies the pure-coordinate rotate-back to the
// TSR cells it detects. Angle 0 (the zero value) means no correction, so
// callers that never rotate need not populate the context.
type TableRotation struct {
	Angle        int
	OrigW, OrigH int
}

type tableBuildMetaCtxKey int

const (
	tableBuildPageNumKey tableBuildMetaCtxKey = iota
	tableBuildRotationKey
	tableBuildModelCallTrackerKey
	tableBuildContinuationKey
)

// ModelCallTracker wraps one model operation (e.g. "TSR") and returns its
// finish callback. It lets the page orchestrator thread the existing
// Parser.trackModelCall seam into the OCR-free table assembler without making
// the low-level table package depend on the parser or on build-tagged types.
type ModelCallTracker func(op string) func()

// WithModelCallTracker stamps a model-call tracker onto ctx for the
// TableBuilder.BuildTable call. A nil tracker is legal and means no telemetry.
func WithModelCallTracker(ctx context.Context, tracker ModelCallTracker) context.Context {
	return context.WithValue(ctx, tableBuildModelCallTrackerKey, tracker)
}

// ModelCallTrackerFrom reads the tracker stamped by WithModelCallTracker.
// Missing values yield nil; callers must guard before invoking it.
func ModelCallTrackerFrom(ctx context.Context) ModelCallTracker {
	tracker, _ := ctx.Value(tableBuildModelCallTrackerKey).(ModelCallTracker)
	return tracker
}

// WithTableBuildMeta stamps the page index and rotation geometry onto ctx for
// the TableBuilder.BuildTable call.
func WithTableBuildMeta(ctx context.Context, pageNum int, rot TableRotation) context.Context {
	ctx = context.WithValue(ctx, tableBuildPageNumKey, pageNum)
	return context.WithValue(ctx, tableBuildRotationKey, rot)
}

// TableBuildMetaFrom reads the page index and rotation geometry stamped by
// WithTableBuildMeta. Missing values yield the identity rotation and page 0.
func TableBuildMetaFrom(ctx context.Context) (pageNum int, rot TableRotation) {
	pageNum, _ = ctx.Value(tableBuildPageNumKey).(int)
	rot, _ = ctx.Value(tableBuildRotationKey).(TableRotation)
	return pageNum, rot
}

// WithTableContinuation stamps whether this table continues one the previous
// page began. The phantom-row merge only applies to those tables.
func WithTableContinuation(ctx context.Context, continuation bool) context.Context {
	return context.WithValue(ctx, tableBuildContinuationKey, continuation)
}

// TableContinuationFrom reads the flag stamped by WithTableContinuation.
// Missing values read as false, so a caller that never sets it keeps the
// ordinary table path.
func TableContinuationFrom(ctx context.Context) bool {
	continuation, _ := ctx.Value(tableBuildContinuationKey).(bool)
	return continuation
}

// NoopTableBuilder is a TableBuilder with no table capability. It lets
// DocAnalyzer implementations that do not exercise tables satisfy the four-
// field contract without importing a concrete (possibly build-tagged) table
// package. Production analyzers override it with a real builder in Table().
type NoopTableBuilder struct{}

func (NoopTableBuilder) BuildTable(context.Context, float64, image.Image, TableMatch, []TextBox) TableItem {
	return TableItem{}
}
