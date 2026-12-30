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

package native

import "math"

func round2(v float32) float32 { return float32(math.Round(float64(v)*100) / 100) }
func round4(v float32) float32 { return float32(math.Round(float64(v)*10000) / 10000) }

// clampCoord clamps v into [0, hi]. A NaN coordinate maps to 0, preserving the
// behavior of the former minf/maxf pair (maxf(NaN, 0) returned 0); Go's builtin
// min/max propagate NaN, which would otherwise leak through ClampBoxes and make
// Wire() drop the marshal error and emit an empty string.
func clampCoord(v, hi float32) float32 {
	if math.IsNaN(float64(v)) {
		v = 0
	}
	return min(max(v, 0), hi)
}
