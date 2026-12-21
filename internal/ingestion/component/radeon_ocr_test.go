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

package component

import "testing"

func TestRadeonMinerU25ProOCRModelSelector(t *testing.T) {
	for _, tc := range []struct {
		selector string
		want     string
	}{
		{"MinerU2.5-Pro@default@Radeon Cloud", "Radeon Cloud"},
		{"MinerU2.5-Pro-2605-1.2B@default@Radeon Cloud", "Radeon Cloud"},
		{"DeepSeek-V4.1-Flash@default@Radeon Cloud", ""},
		{"MinerU2.5-Pro@default@OtherProvider", ""},
	} {
		if got := defaultSelectedPDFOCRProvider(t.Context(), nil, "", tc.selector); got != tc.want {
			t.Errorf("selector %q = %q, want %q", tc.selector, got, tc.want)
		}
	}
}
