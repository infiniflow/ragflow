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

package parser

import (
	"slices"
	"testing"

	"ragflow/internal/entity"
)

// docxCountTables returns the number of top-level table sections.
func docxCountTables(sections []map[string]any) int {
	n := 0
	for _, s := range sections {
		if dt, _ := s["doc_type_kwd"].(string); dt == "table" {
			n++
		}
	}
	return n
}

// docxFirstTableCaption returns the Caption of the first table section.
func docxFirstTableCaption(t *testing.T, sections []map[string]any) string {
	t.Helper()
	for _, s := range sections {
		if dt, _ := s["doc_type_kwd"].(string); dt == "table" {
			td, ok := s["table"].(*entity.TableData)
			if !ok || td == nil {
				t.Fatalf("table section missing *entity.TableData")
			}
			return td.Caption
		}
	}
	t.Fatal("no table section found")
	return ""
}

// docxHasText reports whether a standalone text section carries exactly want.
func docxHasText(sections []map[string]any, want string) bool {
	for _, s := range sections {
		if dt, _ := s["doc_type_kwd"].(string); dt == "text" {
			if txt, _ := s["text"].(string); txt == want {
				return true
			}
		}
	}
	return false
}

// A Caption-styled paragraph (office_oxide 0.1.16 emits "style":"Caption")
// immediately above a table must be attached as the table caption and must
// NOT be emitted as its own text section. Before office_oxide exposed the
// style field this required re-parsing word/document.xml (docx_caption_scan.go);
// now the IR carries it directly.
func TestBuildDOCXJSONSections_TableCaption_FromStyle(t *testing.T) {
	ir := `{"sections":[{"elements":[
		{"type":"paragraph","style":"Caption","content":[{"type":"text","text":"设备流转明细"}]},
		{"type":"table","rows":[{"cells":[{"content":[{"type":"paragraph","content":[{"type":"text","text":"A1"}]}]},{"content":[{"type":"paragraph","content":[{"type":"text","text":"B1"}]}]}]}]}
	]}]}`
	sections := buildDOCXJSONSections(ir, newOfficeMediaSink(t.Context(), officeMediaFormatDOCX))
	if got := docxFirstTableCaption(t, sections); got != "设备流转明细" {
		t.Errorf("caption = %q, want %q", got, "设备流转明细")
	}
	if docxHasText(sections, "设备流转明细") {
		t.Error("Caption-styled paragraph must be consumed as caption, not left as a text section")
	}
}

// An explicit Caption-styled paragraph wins over the synthesized
// heading-location caption when both precede the table.
func TestBuildDOCXJSONSections_TableCaption_StylePreferredOverHeading(t *testing.T) {
	ir := `{"sections":[{"elements":[
		{"type":"heading","level":1,"content":[{"type":"text","text":"设备台账"}]},
		{"type":"paragraph","style":"Caption","content":[{"type":"text","text":"设备流转明细"}]},
		{"type":"table","rows":[{"cells":[{"content":[{"type":"paragraph","content":[{"type":"text","text":"A1"}]}]},{"content":[{"type":"paragraph","content":[{"type":"text","text":"B1"}]}]}]}]}
	]}]}`
	sections := buildDOCXJSONSections(ir, newOfficeMediaSink(t.Context(), officeMediaFormatDOCX))
	if got := docxFirstTableCaption(t, sections); got != "设备流转明细" {
		t.Errorf("caption = %q, want explicit caption %q", got, "设备流转明细")
	}
}

// office_oxide reports built-in Caption as the capitalized name; the match
// must be case-insensitive so "caption" (or any casing) is still recognized.
func TestBuildDOCXJSONSections_TableCaption_StyleCaseInsensitive(t *testing.T) {
	ir := `{"sections":[{"elements":[
		{"type":"paragraph","style":"caption","content":[{"type":"text","text":"设备流转明细"}]},
		{"type":"table","rows":[{"cells":[{"content":[{"type":"paragraph","content":[{"type":"text","text":"A1"}]}]}]}]}
	]}]}`
	sections := buildDOCXJSONSections(ir, newOfficeMediaSink(t.Context(), officeMediaFormatDOCX))
	if got := docxFirstTableCaption(t, sections); got != "设备流转明细" {
		t.Errorf("caption = %q, want %q", got, "设备流转明细")
	}
}

// A Caption-styled paragraph with NO following table is not a caption; it
// must be emitted as an ordinary text section (never silently dropped).
func TestBuildDOCXJSONSections_TableCaption_StyleWithoutTableEmittedAsText(t *testing.T) {
	ir := `{"sections":[{"elements":[
		{"type":"paragraph","style":"Caption","content":[{"type":"text","text":"孤立题注"}]}
	]}]}`
	sections := buildDOCXJSONSections(ir, newOfficeMediaSink(t.Context(), officeMediaFormatDOCX))
	if docxCountTables(sections) != 0 {
		t.Errorf("expected no table sections, got %d", docxCountTables(sections))
	}
	if !docxHasText(sections, "孤立题注") {
		t.Error("orphan Caption-styled paragraph must be emitted as a text section")
	}
}

// The caption of a picture is text where the author put it: a report with
// captioned pictures must not lose them, or show one as the title of a table.
func TestBuildDOCXJSONSections_CaptionOfPictureStaysInPlace(t *testing.T) {
	const (
		picture = `{"type":"image","data":"iVBORw0KGgo="}`
		table   = docxCaptionTableBody
		blank   = `{"type":"paragraph","content":[]}`
	)
	text := func(style, value string) string {
		return `{"type":"paragraph","style":"` + style + `","content":[{"type":"text","text":"` + value + `"}]}`
	}
	caption := func(value string) string { return text("Caption", value) }
	heading := func(value string) string {
		return `{"type":"heading","level":1,"content":[{"type":"text","text":"` + value + `"}]}`
	}
	sales, costs := text("", "Sales rose."), text("", "Costs fell.")
	for name, tc := range map[string]struct {
		elements []string
		want     []string
	}{
		"two pictures, then a table": {
			[]string{picture, caption("Figure 1: Sales"), sales, picture, blank, caption("Abbildung 2: Kosten"), costs, table},
			[]string{"picture", "Figure 1: Sales", "Sales rose.", "picture", "Abbildung 2: Kosten", "Costs fell.", "[]"},
		},
		"caption above its picture": {
			[]string{caption("Sales"), picture, table},
			[]string{"Sales", "picture", "[]"},
		},
		"table title below a picture": {
			[]string{picture, caption("表1 费用"), text("", "单位：万元"), table},
			[]string{"picture", "单位：万元", "[表1 费用]"},
		},
		"other table labels below a picture": {
			[]string{picture, caption("Tab. 1 Costs"), costs, table, picture, caption("表1费用"), costs, table, picture, caption("TABLE II. SALES"), sales, table},
			[]string{"picture", "Costs fell.", "[Tab. 1 Costs]", "picture", "Costs fell.", "[表1费用]", "picture", "Sales rose.", "[TABLE II. SALES]"},
		},
		"picture captions that only look like a table label": {
			[]string{picture, caption("表面处理后的样品"), costs, picture, caption("Tablets on a desk"), costs, table},
			[]string{"picture", "表面处理后的样品", "Costs fell.", "picture", "Tablets on a desk", "Costs fell.", "[]"},
		},
		"a picture and a table": {
			[]string{picture, caption("Figure 1: Sales"), caption("Costs"), table},
			[]string{"picture", "Figure 1: Sales", "[Costs]"},
		},
		"grid of photos": {
			[]string{table, caption("Figure 1: Sales"), table},
			[]string{"[]", "Figure 1: Sales", "[]"},
		},
		"table on the page after a picture": {
			[]string{picture, `{"type":"page_break"}`, caption("Costs"), table},
			[]string{"picture", "[Costs]"},
		},
		"two captions above a table": {
			[]string{caption("表1 费用"), caption("Table 1: Costs"), table},
			[]string{"表1 费用", "[Table 1: Costs]"},
		},
		"caption below the last table": {
			[]string{table, caption("Table 1: Costs"), costs},
			[]string{"[]", "Table 1: Costs", "Costs fell."},
		},
		"contents list removed": {
			[]string{text("", "Contents"), text("", "Sales .... 2"), text("", "Costs .... 3"), text("", "Two chapters."), heading("Sales"), picture, caption("Figure 1: Sales"), heading("Costs"), caption("Table 1: Costs"), table},
			[]string{"Two chapters.", "Sales", "picture", "Figure 1: Sales", "Costs", "[Table 1: Costs]"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, _ := recordingMediaContext()
			var got []string
			for _, s := range buildDOCXJSONSectionsCore(docxCaptionTableIR(tc.elements...), newOfficeMediaSink(ctx, officeMediaFormatDOCX), docxSectionOptions{removeTOC: true}) {
				if table, ok := s["table"].(*entity.TableData); ok {
					got = append(got, "["+table.Caption+"]")
				} else if s["doc_type_kwd"] == "image" {
					got = append(got, "picture")
				} else {
					got = append(got, s["text"].(string))
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("reading = %q, want %q", got, tc.want)
			}
		})
	}
}

// A plain (non-Caption) paragraph above a table must never become a caption;
// only the heading hierarchy is used for it.
func TestBuildDOCXJSONSections_TableCaption_NonCaptionParagraphIgnored(t *testing.T) {
	ir := `{"sections":[{"elements":[
		{"type":"paragraph","content":[{"type":"text","text":"设备流转明细"}]},
		{"type":"table","rows":[{"cells":[{"content":[{"type":"paragraph","content":[{"type":"text","text":"A1"}]}]}]}]}
	]}]}`
	sections := buildDOCXJSONSections(ir, newOfficeMediaSink(t.Context(), officeMediaFormatDOCX))
	if got := docxFirstTableCaption(t, sections); got == "设备流转明细" {
		t.Errorf("plain paragraph must not become a caption, got %q", got)
	}
}

// Regression for the old .doc split workaround (office_oxide#456): a 1-row
// table immediately followed by a same-width multi-row table must NOT be
// merged into one section. office_oxide 0.1.16 no longer splits .doc tables,
// so the structural proxy in buildDOCXJSONSectionsCore is gone and two
// adjacent tables stay distinct.
func TestBuildDOCXJSONSections_AdjacentTablesNotMerged(t *testing.T) {
	ir := `{"sections":[{"elements":[
		{"type":"table","rows":[{"cells":[{"content":[{"type":"paragraph","content":[{"type":"text","text":"H"}]}]}]}]},
		{"type":"table","rows":[
			{"cells":[{"content":[{"type":"paragraph","content":[{"type":"text","text":"A1"}]}]}]},
			{"cells":[{"content":[{"type":"paragraph","content":[{"type":"text","text":"A2"}]}]}]},
			{"cells":[{"content":[{"type":"paragraph","content":[{"type":"text","text":"A3"}]}]}]}
		]}
	]}]}`
	sections := buildDOCXJSONSections(ir, newOfficeMediaSink(t.Context(), officeMediaFormatDOCX))
	if got := docxCountTables(sections); got != 2 {
		t.Errorf("adjacent tables must stay distinct, got %d tables (want 2)", got)
	}
}
