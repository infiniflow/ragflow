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

package table

import (
	"testing"

	pdf "ragflow/internal/deepdoc/parser/pdf/type"
)

// Real TSR output and OCR text boxes for asset-recovery-services-sd-zh-tw.pdf,
// document page 13 ("服務條款與條件"), captured from the Python 0.27.x pipeline
// on 2026-12-23. The page carries a two-line header and three data rows, so the
// physical grid has 5 rows; TSR emits 15 "table row" components for it because
// the long wrapped text in the third column is detected as one row per line.
func realAssetPage13() ([]pdf.TSRCell, []pdf.TextBox) {
	cells := []pdf.TSRCell{
		{X0: 60.40, Y0: 2582.62, X1: 553.41, Y1: 2941.99, Score: 0.89, Label: "table"},
		{X0: 117.67, Y0: 2592.14, X1: 293.60, Y1: 2943.75, Score: 0.89, Label: "table column"},
		{X0: 57.30, Y0: 2592.14, X1: 117.93, Y1: 2943.75, Score: 0.89, Label: "table column"},
		{X0: 296.78, Y0: 2592.14, X1: 553.33, Y1: 2943.75, Score: 0.86, Label: "table column"},
		{X0: 57.21, Y0: 2622.90, X1: 554.75, Y1: 2653.36, Score: 0.76, Label: "table row"},
		{X0: 55.52, Y0: 2906.75, X1: 565.27, Y1: 2925.76, Score: 0.67, Label: "table row"},
		{X0: 57.21, Y0: 2653.23, X1: 554.75, Y1: 2683.66, Score: 0.65, Label: "table row"},
		{X0: 56.14, Y0: 2888.22, X1: 554.75, Y1: 2906.86, Score: 0.61, Label: "table row"},
		{X0: 56.82, Y0: 2869.34, X1: 554.75, Y1: 2888.21, Score: 0.56, Label: "table row"},
		{X0: 56.47, Y0: 2925.69, X1: 565.58, Y1: 2943.71, Score: 0.52, Label: "table row"},
		{X0: 57.21, Y0: 2595.38, X1: 554.75, Y1: 2622.03, Score: 0.49, Label: "table row"},
		{X0: 56.85, Y0: 2681.51, X1: 554.75, Y1: 2733.11, Score: 0.37, Label: "table row"},
		{X0: 57.21, Y0: 2732.99, X1: 556.24, Y1: 2757.36, Score: 0.32, Label: "table row"},
		{X0: 56.52, Y0: 2850.92, X1: 554.75, Y1: 2869.45, Score: 0.31, Label: "table row"},
		{X0: 56.67, Y0: 2756.46, X1: 554.75, Y1: 2776.54, Score: 0.29, Label: "table row"},
		{X0: 57.21, Y0: 2832.00, X1: 554.75, Y1: 2851.59, Score: 0.28, Label: "table row"},
		{X0: 57.19, Y0: 2813.20, X1: 554.98, Y1: 2832.13, Score: 0.27, Label: "table row"},
		{X0: 57.21, Y0: 2580.04, X1: 554.75, Y1: 2592.54, Score: 0.22, Label: "table row"},
		{X0: 57.21, Y0: 2775.39, X1: 554.75, Y1: 2797.17, Score: 0.21, Label: "table row"},
		{X0: 57.10, Y0: 2684.28, X1: 118.95, Y1: 2735.98, Score: 0.66, Label: "table spanning cell"},
		{X0: 58.19, Y0: 2594.28, X1: 117.98, Y1: 2653.40, Score: 0.52, Label: "table spanning cell"},
		{X0: 57.56, Y0: 2654.53, X1: 117.47, Y1: 2685.22, Score: 0.50, Label: "table spanning cell"},
		{X0: 56.46, Y0: 2752.09, X1: 120.25, Y1: 2943.00, Score: 0.40, Label: "table spanning cell"},
		{X0: 117.03, Y0: 2751.63, X1: 259.73, Y1: 2940.83, Score: 0.29, Label: "table spanning cell"},
	}
	boxes := []pdf.TextBox{
		{X0: 271.00, X1: 408.33, Top: 2605.00, Bottom: 2613.67, LayoutType: "table", Text: "\u60a8\u8cfc\u8cb7\u670d\u52d9\u6240\u9069\u7528\u7684\u689d\u6b3e\u8207\u689d\u4ef6"},
		{X0: 67.67, X1: 107.67, Top: 2609.67, Bottom: 2620.33, LayoutType: "table", Text: "\u5ba2\u5728"},
		{X0: 77.33, X1: 98.67, Top: 2627.67, Bottom: 2639.67, LayoutType: "table", Text: "\u6236\u6240\u5730\u9ede"},
		{X0: 173.00, X1: 251.00, Top: 2636.00, Bottom: 2645.00, LayoutType: "table", Text: "\u5ba2\u6236\u76f4\u63a5\u8cfc\u8cb7\u670d\u52d9"},
		{X0: 366.00, X1: 494.00, Top: 2636.33, Bottom: 2645.00, LayoutType: "table", Text: "\u5ba2\u6236\u900f\u904e\u6388\u6b0a\u7d93\u92b7\u5546\u8cfc\u8cb7\u670d\u52d9"},
		{X0: 127.67, X1: 188.67, Top: 2663.33, Bottom: 2672.67, LayoutType: "table", Text: "Dell.com/CTS"},
		{X0: 307.67, X1: 369.00, Top: 2663.33, Bottom: 2672.67, LayoutType: "table", Text: "Dell.com/CTS"},
		{X0: 58.00, X1: 89.00, Top: 2697.33, Bottom: 2708.67, LayoutType: "table", Text: "\u52a0\u62ff\u5927"},
		{X0: 127.67, X1: 186.67, Top: 2698.67, Bottom: 2707.67, LayoutType: "table", Text: "Dell.ca/terms"},
		{X0: 187.67, X1: 215.00, Top: 2697.67, Bottom: 2709.00, LayoutType: "table", Text: " (\u82f1\u6587)"},
		{X0: 307.33, X1: 366.00, Top: 2697.33, Bottom: 2707.67, LayoutType: "table", Text: "Dell.ca/terms"},
		{X0: 368.33, X1: 394.67, Top: 2698.00, Bottom: 2708.33, LayoutType: "table", Text: " (\u82f1\u6587)"},
		{X0: 127.33, X1: 206.00, Top: 2716.67, Bottom: 2726.00, LayoutType: "table", Text: "Dell.ca/conditions"},
		{X0: 208.00, X1: 267.67, Top: 2716.00, Bottom: 2726.33, LayoutType: "table", Text: " (\u6cd5\u6587-\u52a0\u62ff\u5927)"},
		{X0: 307.33, X1: 386.00, Top: 2716.67, Bottom: 2726.00, LayoutType: "table", Text: "Dell.ca/conditions "},
		{X0: 389.33, X1: 447.33, Top: 2716.33, Bottom: 2726.00, LayoutType: "table", Text: "(\u6cd5\u6587-\u52a0\u62ff\u5927)"},
		{X0: 128.00, X1: 294.33, Top: 2743.67, Bottom: 2754.33, LayoutType: "table", Text: "\u570b\u5bb6/\u5730\u5340\u7279\u5b9a\u7684\u7576\u5730Dell.com \u7db2\u7ad9\u6216"},
		{X0: 59.00, X1: 108.67, Top: 2747.33, Bottom: 2757.67, LayoutType: "table", Text: "\u62c9\u4e01\u7f8e\u6d32\u8207"},
		{X0: 313.33, X1: 552.33, Top: 2744.00, Bottom: 2753.00, LayoutType: "table", Text: "\u300a\u670d\u52d9\u8aaa\u660e\u300b\u548c\u60a8\u53ef\u80fd\u5f9e\u92b7\u552e\u65b9\u53d6\u5f97\u4e4b\u5176\u4ed6Dell \u6cd5\u4eba\u670d"},
		{X0: 127.33, X1: 254.33, Top: 2763.00, Bottom: 2772.33, LayoutType: "table", Text: "Dell.com/servicedescription\u3002"},
		{X0: 252.33, X1: 266.00, Top: 2764.33, Bottom: 2770.33, LayoutType: "table", Text: "s*"},
		{X0: 308.00, X1: 552.00, Top: 2763.00, Bottom: 2772.00, LayoutType: "table", Text: "\u52d9\u6587\u4ef6\uff0c\u4e26\u4e0d\u69cb\u6210\u60a8\u8207Dell \u6cd5\u4eba\u4e4b\u9593\u7684\u5354\u5b9a\uff0c\u50c5\u80fd\u7528\u65bc"},
		{X0: 58.67, X1: 98.00, Top: 2766.67, Bottom: 2776.33, LayoutType: "table", Text: "\u6bd4\u6d77"},
		{X0: 58.67, X1: 79.00, Top: 2784.67, Bottom: 2795.33, LayoutType: "table", Text: "\u52a0\u52d2"},
		{X0: 308.33, X1: 546.00, Top: 2782.33, Bottom: 2790.33, LayoutType: "table", Text: "\u8aaa\u660e\u60a8\u81ea\u92b7\u552e\u65b9\u8cfc\u8cb7\u4e4b\u670d\u52d9\u5167\u5bb9\u3001\u5f97\u5230\u670d\u52d9\u6240\u61c9\u5584\u76e1\u4e4b"},
		{X0: 308.00, X1: 546.67, Top: 2801.00, Bottom: 2810.00, LayoutType: "table", Text: "\u7fa9\u52d9\uff0c\u4ee5\u53ca\u6b64\u985e\u670d\u52d9\u4e4b\u9650\u5236\u3002\u56e0\u6b64\uff0c\u672c\u670d\u52d9\u8aaa\u660e\u53ca\u5176\u4ed6"},
		{X0: 308.33, X1: 552.33, Top: 2819.67, Bottom: 2828.33, LayoutType: "table", Text: "\u4efb\u4f55Dell \u6cd5\u4eba\u670d\u52d9\u6587\u4ef6\u4e2d\u6240\u63d0\u53ca\u4e4b\u4efb\u4f55\u300c\u5ba2\u6236\u300d\uff0c\u5728\u6b64"},
		{X0: 308.33, X1: 549.00, Top: 2838.67, Bottom: 2847.33, LayoutType: "table", Text: "\u4e0a\u4e0b\u6587\u4e2d\uff0c\u61c9\u7406\u89e3\u70ba\u60a8\u672c\u4eba\uff0c\u800c\u4efb\u4f55\u63d0\u53ca\u7684Dell \u6cd5\u4eba\uff0c"},
		{X0: 308.00, X1: 552.67, Top: 2857.00, Bottom: 2866.00, LayoutType: "table", Text: "\u61c9\u50c5\u7406\u89e3\u70ba\u4ee3\u8868\u60a8\u670d\u52d9\u63d0\u4f9b\u8005\u63d0\u4f9b\u670d\u52d9\u4e4bDell \u6cd5\u4eba\u3002\u6b64"},
		{X0: 308.67, X1: 552.33, Top: 2876.67, Bottom: 2884.67, LayoutType: "table", Text: "\u8655\u6240\u8ff0\u4e4b\u670d\u52d9\uff0c\u60a8\u8207Dell \u6cd5\u4eba\u4e26\u7121\u76f4\u63a5\u5408\u7d04\u95dc\u4fc2\u3002\u70ba\u907f"},
		{X0: 308.00, X1: 552.33, Top: 2895.00, Bottom: 2904.00, LayoutType: "table", Text: "\u514d\u7522\u751f\u7591\u554f\uff0c\u4efb\u4f55\u4ed8\u6b3e\u689d\u6b3e\u6216\u5176\u4ed6\u5408\u7d04\u689d\u6b3e(\u5728\u672c\u8cea\u4e0a\u50c5"},
		{X0: 308.00, X1: 552.33, Top: 2913.67, Bottom: 2922.33, LayoutType: "table", Text: "\u76f4\u63a5\u8207\u8cfc\u8cb7\u8005\u548c\u92b7\u552e\u8005\u76f8\u95dc)\u5747\u4e0d\u9069\u7528\u65bc\u60a8\uff0c\u6709\u95dc\u7684\u4ed8\u6b3e"},
		{X0: 308.67, X1: 524.67, Top: 2933.33, Bottom: 2941.00, LayoutType: "table", Text: "\u689d\u6b3e\u6216\u5176\u4ed6\u5408\u7d04\u689d\u6b3e\uff0c\u5c07\u7531\u60a8\u8207\u92b7\u552e\u8005\u9054\u6210\u5354\u5b9a\u3002"},
	}
	return cells, boxes
}

func TestMergeContinuationRowComponents_RealAssetPage(t *testing.T) {
	cells, boxes := realAssetPage13()

	before := GridRowBands(cells)
	if len(before) != 15 {
		t.Fatalf("precondition: expected 15 TSR row bands, got %d", len(before))
	}

	merged := MergeContinuationRowComponents(cells, boxes, nil)
	after := GridRowBands(merged)
	if len(after) != 5 {
		t.Fatalf("expected 5 row bands after the merge, got %d", len(after))
	}
}
