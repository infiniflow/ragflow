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
	"encoding/base64"
	"slices"
	"strings"
	"testing"

	"ragflow/internal/entity"
)

func TestBuildDOCXJSONSections_Notes(t *testing.T) {
	text := func(s string) string { return `{"type":"text","text":"` + s + `"}` }
	paragraph := func(runs ...string) string {
		return `{"type":"paragraph","content":[` + strings.Join(runs, ",") + `]}`
	}
	table := func(cell string) string {
		return `{"type":"table","rows":[{"cells":[{"content":[` + cell + `]}]}]}`
	}
	list := func(item string) string { return `{"type":"list","items":[{"content":[` + item + `]}]}` }
	note := func(kind, id, content string) string {
		return `{"type":"` + kind + `","id":` + id + `,"content":[` + content + `]}`
	}
	const foot, end = `{"type":"footnote_ref","note_id":2}`, `{"type":"endnote_ref","note_id":2}`
	refundable := note("footnote", "2", paragraph(text(" Refundable")))
	friday := note("endnote", "2", paragraph(text(" Until Friday")))

	for _, tc := range []struct {
		name     string
		elements []string
		want     []string
	}{
		{"inside a sentence", []string{paragraph(text("Terms"), foot, text(", dates"), end, text(".")), refundable, friday},
			[]string{"Terms (Refundable), dates (Until Friday)."}},
		{"after a sentence", []string{paragraph(text("合同生效。"), foot), refundable},
			[]string{"合同生效。 (Refundable)"}},
		{"title keeps its text", []string{paragraph(text("Chapter II Fees"), foot), paragraph(text("Article 2 Amount")), refundable},
			[]string{"Chapter II Fees", "(Refundable)", "Article 2 Amount"}},
		{"lines of one paragraph", []string{paragraph(text("Fees"), foot, `{"type":"line_break"}`, text("Paid monthly."), end), refundable, friday},
			[]string{"Fees\nPaid monthly.", "(Refundable) (Until Friday)"}},
		{"heading keeps its text", []string{`{"type":"heading","level":1,"content":[` + text("Fees") + `,` + foot + `,` + end + `]}`, table(paragraph(text("Ten"))), refundable, friday},
			[]string{"Fees", "(Refundable) (Until Friday)", "Table Location: Fees: Ten"}},
		{"caption", []string{`{"type":"paragraph","style":"Caption","content":[` + text("Rates") + `,` + foot + `]}`, table(paragraph(text("Ten"))), refundable},
			[]string{"Rates (Refundable): Ten"}},
		{"table cell", []string{table(paragraph(text("Ten"), foot)), refundable},
			[]string{": Ten (Refundable)"}},
		{"nested list and text box", []string{`{"type":"list","items":[{"content":[],"nested":{"items":[{"content":[` + paragraph(text("Item"), foot) + `]}]}}]}`,
			`{"type":"text_box","content":[` + paragraph(text("Box"), end) + `]}`, refundable, friday},
			[]string{"Item", "(Refundable)", "Box", "(Until Friday)"}},
		{"mark first", []string{paragraph(foot, text("Terms "), end, text(" apply.")), refundable, friday},
			[]string{"(Refundable) Terms (Until Friday) apply."}},
		{"space before the mark", []string{paragraph(text("Terms "), foot, text(", dates "), end, text("apply.")), refundable, friday},
			[]string{"Terms (Refundable), dates (Until Friday) apply."}},
		{"mark without text", []string{paragraph(foot), refundable},
			[]string{"(Refundable)"}},
		{"list and table in a note", []string{paragraph(text("Terms"), foot), note("footnote", "2", list(paragraph(text("Half price")))+`,`+table(paragraph(text("Ten"))))},
			[]string{"Terms", "(Half price Ten)"}},
		{"second reference", []string{paragraph(text("Terms"), foot), paragraph(text("Dates"), foot), refundable},
			[]string{"Terms", "(Refundable)", "Dates"}},
		{"second reference beside the first", []string{paragraph(text("Terms"), foot, foot, text(""), text("apply"), foot, end, text(".")), refundable, friday},
			[]string{"Terms (Refundable) apply (Until Friday)."}},
		{"unused note and missing note", []string{paragraph(text("Terms"), end), refundable},
			[]string{"Terms"}},
		{"comment", []string{paragraph(text("Terms"), end), `{"type":"endnote","id":2,"marker":"Comment (Ann)","content":[` + paragraph(text("Check this")) + `]}`},
			[]string{"Terms"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A note is stored in the last section, whichever section refers to it.
			last := len(tc.elements) - 1
			ir := `{"sections":[{"elements":[` + strings.Join(tc.elements[:last], ",") + `]},{"elements":[` + tc.elements[last] + `]}]}`
			var got []string
			for _, item := range buildDOCXJSONSections(ir, nil) {
				if td, ok := item["table"].(*entity.TableData); ok {
					got = append(got, td.Caption+": "+td.Grid[0][0].Text)
				} else {
					got = append(got, itemText(item))
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBuildDOCXJSONSections_NoteBesideImage(t *testing.T) {
	image := `{"type":"image","data":"` + base64.StdEncoding.EncodeToString(officeTestPNG(t, 1)) + `"}`
	ir := `{"sections":[{"elements":[
		{"type":"paragraph","content":[{"type":"text","text":"Left"},{"type":"footnote_ref","note_id":2},` + image + `,{"type":"text","text":"Right."}]},
		{"type":"footnote","id":2,"content":[{"type":"paragraph","content":[{"type":"text","text":"Refundable"}]}]}
	]}]}`
	sink, _ := officeMediaTestSink(t, officeMediaFormatDOCX)
	got := buildDOCXJSONSections(ir, sink)
	if len(got) != 3 || got[0]["text"] != "Left (Refundable)" || got[1]["doc_type_kwd"] != "image" || got[2]["text"] != "Right." {
		t.Fatalf("unexpected items: %+v", got)
	}
}

func TestBuildDOCXJSONSections_NoteOfContentsTitle(t *testing.T) {
	line := func(runs string) string { return `{"type":"paragraph","content":[` + runs + `]}` }
	ir := `{"sections":[{"elements":[` + strings.Join([]string{
		line(`{"type":"text","text":"Contents"},{"type":"footnote_ref","note_id":2}`),
		line(`{"type":"text","text":"Fees .... 1"}`),
		line(`{"type":"text","text":"Welcome"}`),
		`{"type":"heading","level":1,"content":[{"type":"text","text":"Fees"}]}`,
		`{"type":"footnote","id":2,"content":[` + line(`{"type":"text","text":"Refundable"}`) + `]}`,
	}, ",") + `]}]}`
	for removeTOC, want := range map[bool]string{
		false: "Contents\n(Refundable)\nFees .... 1\nWelcome\nFees",
		true:  "Welcome\nFees",
	} {
		var got []string
		for _, item := range buildDOCXJSONSectionsCore(ir, nil, docxSectionOptions{removeTOC: removeTOC}) {
			got = append(got, itemText(item))
		}
		if text := strings.Join(got, "\n"); text != want {
			t.Errorf("removeTOC %v: got %q, want %q", removeTOC, text, want)
		}
	}
}
