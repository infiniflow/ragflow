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

package layout

import (
	pdf "ragflow/internal/deepdoc/parser/pdf/type"
	"testing"
)

func TestMergeSameBullet(t *testing.T) {
	boxes := []pdf.TextBox{
		{Text: "* item 1", Top: 100, Bottom: 112, X0: 50, X1: 200},
		{Text: "* item 2", Top: 114, Bottom: 126, X0: 50, X1: 200},
	}
	result := MergeSameBullet(boxes, nil)
	if len(result) != 1 {
		t.Errorf("expected 1 merged box, got %d", len(result))
	}
}

func TestMergeSameBulletNoMerge(t *testing.T) {
	boxes := []pdf.TextBox{
		{Text: "A item", Top: 100, Bottom: 112, X0: 50, X1: 200},
		{Text: "B item", Top: 114, Bottom: 126, X0: 50, X1: 200},
	}
	result := MergeSameBullet(boxes, nil)
	if len(result) != 2 {
		t.Error("different first chars should not merge")
	}
}

func TestMergeSameBulletChinese(t *testing.T) {
	// Chinese chars start, should not merge via bullet rule
	boxes := []pdf.TextBox{
		{Text: "测试文本", Top: 100, Bottom: 112, X0: 50, X1: 200},
		{Text: "测试内容", Top: 114, Bottom: 126, X0: 50, X1: 200},
	}
	result := MergeSameBullet(boxes, nil)
	if len(result) != 2 {
		t.Error("Chinese chars should not merge via bullet rule")
	}
}
