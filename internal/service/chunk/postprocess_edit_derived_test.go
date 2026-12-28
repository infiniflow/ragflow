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

package chunk

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"ragflow/internal/agent/runtime"
	"ragflow/internal/engine/types"
	"ragflow/internal/entity"
	"ragflow/internal/ingestion/component"
)

// editDerivedSvc builds a ChunkService whose post-chunker seams are stubs.
// extractTransform and tokenizerInspect observe the real data flowing through
// the two stages; both stubs respect the Extractor skip-check semantics of the
// production components (a field already present is not re-derived).
func editDerivedSvc(
	t *testing.T,
	dslJSON []byte,
	extractTransform func(map[string]any),
	tokenizerInspect func(map[string]any),
	loadErr error,
) *ChunkService {
	t.Helper()
	return &ChunkService{
		loadPipelineDSLFunc: func(context.Context, bool, string, *string, *string) ([]byte, error) {
			if loadErr != nil {
				return nil, loadErr
			}
			return dslJSON, nil
		},
		postChunkFactoryFunc: func(name string, _ map[string]any) (runtime.Component, error) {
			return &recordingComponent{name: name, seen: &[]string{}, invoke: func(in map[string]any) (map[string]any, error) {
				chunks := chunkMapsFromInputs(t, in)
				if tokenizerInspect != nil {
					tokenizerInspect(chunks[0])
				}
				return map[string]any{"chunks": chunks}, nil
			}}, nil
		},
		postChunkDirectFunc: func(_ context.Context, req component.PostChunkDirectRequest) (map[string]any, error) {
			if len(req.Chunks) > 0 && extractTransform != nil {
				extractTransform(req.Chunks[0])
			}
			return map[string]any{"chunks": req.Chunks}, nil
		},
	}
}

func editDerivedDSL(t *testing.T) []byte {
	t.Helper()
	b, err := json.Marshal(dslFromJSON(t, chainDSLWithExtractor))
	if err != nil {
		t.Fatalf("marshal DSL: %v", err)
	}
	return b
}

func editDerivedEntity() (*entity.Document, *entity.Knowledgebase) {
	return &entity.Document{}, &entity.Knowledgebase{ID: "kb-1", TenantID: "tenant-1"}
}

// #1: a user-edited tag_feas must survive the Extractor re-deriving tags from
// the unchanged body. The Extractor here produces a DIFFERENT tag set, so an
// implementation that copies every derived column back overwrites the user's
// value and this test fails.
func TestDeriveFieldsFromDSL_UserEditedTagFeasSurvivesReExtraction(t *testing.T) {
	userTags := map[string]float64{"user-tag": 5}
	transform := func(ck map[string]any) {
		// The real tagger always re-derives from content; it does not skip.
		ck["tag_feas"] = map[string]float64{"derived-tag": 3}
	}
	svc := editDerivedSvc(t, editDerivedDSL(t), transform, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{
		"content_with_weight": "new body",
		"tag_feas":            userTags,
	}
	existing := map[string]interface{}{
		"doc_id":   "doc-a",
		"tag_feas": map[string]float64{"old-tag": 1},
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	got, ok := d["tag_feas"].(map[string]float64)
	if !ok || len(got) != 1 || got["user-tag"] != 5 {
		t.Fatalf("tag_feas = %#v, want user value {user-tag:5}", d["tag_feas"])
	}
}

// #1 edge: an explicit clear (empty map) is a user edit too and must not be
// restored by a re-derived tag set.
func TestDeriveFieldsFromDSL_UserClearedTagFeasStaysEmpty(t *testing.T) {
	transform := func(ck map[string]any) {
		ck["tag_feas"] = map[string]float64{"derived-tag": 3}
	}
	svc := editDerivedSvc(t, editDerivedDSL(t), transform, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{
		"content_with_weight": "new body",
		"tag_feas":            map[string]float64{},
	}
	existing := map[string]interface{}{"tag_feas": map[string]float64{"old-tag": 1}}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	got, ok := d["tag_feas"].(map[string]float64)
	if !ok || len(got) != 0 {
		t.Fatalf("tag_feas = %#v, want empty map", d["tag_feas"])
	}
}

// #1 guard: when the user did not touch tags, the freshly derived tags ARE
// written back (this must keep working after the fix).
func TestDeriveFieldsFromDSL_ContentEditGetsDerivedTagFeas(t *testing.T) {
	transform := func(ck map[string]any) {
		ck["tag_feas"] = map[string]float64{"derived-tag": 3}
	}
	svc := editDerivedSvc(t, editDerivedDSL(t), transform, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{"content_with_weight": "new body"}
	existing := map[string]interface{}{"tag_feas": map[string]float64{"old-tag": 1}}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	got, ok := d["tag_feas"].(map[string]float64)
	if !ok || got["derived-tag"] != 3 {
		t.Fatalf("tag_feas = %#v, want derived value", d["tag_feas"])
	}
}

// #2: editing the body must re-derive summary from the new content instead of
// feeding the stale stored summary to the Tokenizer (which would keep
// content_ltks frozen on the old summary). The Extractor stub respects the
// skip check: it only produces a summary when none is present in the input.
func TestDeriveFieldsFromDSL_ContentEditReDerivesSummary(t *testing.T) {
	var extractorSawSummary any
	var tokenizerSawSummary any
	transform := func(ck map[string]any) {
		extractorSawSummary = ck["summary"]
		if _, exists := ck["summary"]; !exists {
			ck["summary"] = "fresh-summary"
		}
	}
	inspect := func(ck map[string]any) {
		tokenizerSawSummary = ck["summary"]
	}
	svc := editDerivedSvc(t, editDerivedDSL(t), transform, inspect, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{"content_with_weight": "new body"}
	existing := map[string]interface{}{"summary": "stale-summary"}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if extractorSawSummary != nil {
		t.Fatalf("Extractor saw stale summary %v, want it absent so it can re-derive", extractorSawSummary)
	}
	if tokenizerSawSummary != "fresh-summary" {
		t.Fatalf("Tokenizer saw summary %v, want fresh-summary", tokenizerSawSummary)
	}
	if d["summary"] != "fresh-summary" {
		t.Fatalf("summary = %v, want fresh-summary", d["summary"])
	}
}

// #2 guard: a user-edited summary is preserved (skip check) and written back.
func TestDeriveFieldsFromDSL_UserEditedSummarySurvives(t *testing.T) {
	var extractorSawSummary any
	transform := func(ck map[string]any) {
		extractorSawSummary = ck["summary"]
		if _, exists := ck["summary"]; !exists {
			ck["summary"] = "derived-summary"
		}
	}
	svc := editDerivedSvc(t, editDerivedDSL(t), transform, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{
		"content_with_weight": "new body",
		"summary":             "user-summary",
	}
	existing := map[string]interface{}{"summary": "stale-summary"}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if extractorSawSummary != "user-summary" {
		t.Fatalf("Extractor saw summary %v, want user-summary", extractorSawSummary)
	}
	if d["summary"] != "user-summary" {
		t.Fatalf("summary = %v, want user-summary", d["summary"])
	}
}

// #3 guard: a user-edited keyword is preserved (skip check) and written back,
// even though the engine row carries a stale keyword.
func TestDeriveFieldsFromDSL_UserEditedKeywordsSurvive(t *testing.T) {
	var extractorSawKeywords []string
	transform := func(ck map[string]any) {
		if v, ok := ck["keywords"].([]string); ok {
			extractorSawKeywords = v
		}
		if _, exists := ck["keywords"]; !exists {
			ck["keywords"] = []string{"derived-kw"}
			ck["important_kwd"] = []string{"derived-kw"}
		}
	}
	svc := editDerivedSvc(t, editDerivedDSL(t), transform, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{
		"content_with_weight": "new body",
		"important_kwd":       []string{"user-kw"},
	}
	existing := map[string]interface{}{"important_kwd": []string{"stale-kw"}}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if len(extractorSawKeywords) != 1 || extractorSawKeywords[0] != "user-kw" {
		t.Fatalf("Extractor saw keywords %v, want [user-kw]", extractorSawKeywords)
	}
	got := stringListValue(d["important_kwd"])
	if len(got) != 1 || got[0] != "user-kw" {
		t.Fatalf("important_kwd = %v, want [user-kw]", got)
	}
}

// Error path: a DSL load failure leaves d untouched.
func TestDeriveFieldsFromDSL_LoadErrorLeavesDUnchanged(t *testing.T) {
	svc := editDerivedSvc(t, nil, nil, nil, errors.New("dsl down"))
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{"content_with_weight": "new body"}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, nil); err == nil {
		t.Fatal("expected DSL load error")
	}
	if len(d) != 1 || d["content_with_weight"] != "new body" {
		t.Fatalf("d mutated on load error: %#v", d)
	}
}

// Combined behavioral fixture: user edits only tag_kwd/tag_feas while the row
// carries stale keywords and summary. Both user fields must survive and the
// stale derived fields must be re-derived, in a single edit.
func TestDeriveFieldsFromDSL_MixedEditKeepsUserFieldsReDerivesRest(t *testing.T) {
	transform := func(ck map[string]any) {
		if _, exists := ck["keywords"]; !exists {
			ck["keywords"] = []string{"fresh-kw"}
			ck["important_kwd"] = []string{"fresh-kw"}
		}
		if _, exists := ck["summary"]; !exists {
			ck["summary"] = "fresh-summary"
		}
		ck["tag_feas"] = map[string]float64{"derived-tag": 3}
	}
	svc := editDerivedSvc(t, editDerivedDSL(t), transform, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{
		"content_with_weight": "new body",
		"tag_kwd":             []string{"user-tag-kwd"},
		"tag_feas":            map[string]float64{"user-tag": 5},
	}
	existing := map[string]interface{}{
		"important_kwd": []string{"stale-kw"},
		"summary":       "stale-summary",
		"tag_feas":      map[string]float64{"old-tag": 1},
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if got := stringListValue(d["tag_kwd"]); len(got) != 1 || got[0] != "user-tag-kwd" {
		t.Fatalf("tag_kwd = %v, want [user-tag-kwd]", got)
	}
	if got, ok := d["tag_feas"].(map[string]float64); !ok || got["user-tag"] != 5 {
		t.Fatalf("tag_feas = %#v, want user value", d["tag_feas"])
	}
	if got := stringListValue(d["important_kwd"]); len(got) != 1 || got[0] != "fresh-kw" {
		t.Fatalf("important_kwd = %v, want [fresh-kw]", got)
	}
	if d["summary"] != "fresh-summary" {
		t.Fatalf("summary = %v, want fresh-summary", d["summary"])
	}
}

// Finding 2 (review): a metadata-only edit (no body change) must keep the
// stored derived fields as extractor input so the Extractor's skip checks
// short-circuit. No LLM extraction should run, so no chat error can fail the
// edit. The stub mirrors the real Extractor: it only "extracts" a field when
// its input key is absent, so "wouldExtract" means a field reached the LLM.
func TestDeriveFieldsFromDSL_MetadataOnlyEditSkipsExtraction(t *testing.T) {
	wouldExtract := []string{}
	transform := func(ck map[string]any) {
		for _, key := range []string{"keywords", "questions", "summary"} {
			if _, exists := ck[key]; !exists {
				wouldExtract = append(wouldExtract, key)
			}
		}
	}
	svc := editDerivedSvc(t, editDerivedDSL(t), transform, nil, nil)
	doc, kb := editDerivedEntity()
	// No content change: only "available" submitted, as a metadata toggle.
	d := map[string]interface{}{
		"available_int": 0,
	}
	existing := map[string]interface{}{
		"content_with_weight": "unchanged body",
		"important_kwd":       []string{"stored-kw"},
		"question_kwd":        []string{"stored-q"},
		"summary":             "stored-summary",
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if len(wouldExtract) != 0 {
		t.Fatalf("fields %v would be re-extracted on a metadata-only edit; stored derived fields should have short-circuited them", wouldExtract)
	}
}

// Finding 2 adversarial counterpart: a body change MUST still drop the stored
// derived fields so they are re-derived from the new text. This guards the
// original PR fix while the metadata-only branch is added.
func TestDeriveFieldsFromDSL_BodyChangeStillReDerives(t *testing.T) {
	extractorSawKeywords := []string{"<unset>"}
	transform := func(ck map[string]any) {
		if v, ok := ck["keywords"].([]string); ok {
			extractorSawKeywords = v
		} else if ck["keywords"] == nil {
			extractorSawKeywords = nil
		}
	}
	svc := editDerivedSvc(t, editDerivedDSL(t), transform, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{"content_with_weight": "brand new body"}
	existing := map[string]interface{}{
		"content_with_weight": "old body",
		"important_kwd":       []string{"stale-kw"},
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if len(extractorSawKeywords) != 0 {
		t.Fatalf("Extractor saw keywords %v on a body change, want none so they are re-derived", extractorSawKeywords)
	}
}

// Finding 2 boundary: body unchanged but the user explicitly edits keywords.
// The new value must reach the Extractor (skip check honors it), not the stale
// stored one, and must not be overwritten on copyback.
func TestDeriveFieldsFromDSL_UnchangedBodyWithExplicitKeywordEdit(t *testing.T) {
	var extractorSaw []string
	transform := func(ck map[string]any) {
		if v, ok := ck["keywords"].([]string); ok {
			extractorSaw = v
		}
	}
	svc := editDerivedSvc(t, editDerivedDSL(t), transform, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{
		"content_with_weight": "unchanged body",
		"important_kwd":       []string{"user-kw"},
	}
	existing := map[string]interface{}{
		"content_with_weight": "unchanged body",
		"important_kwd":       []string{"stale-kw"},
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if len(extractorSaw) != 1 || extractorSaw[0] != "user-kw" {
		t.Fatalf("Extractor saw keywords %v, want [user-kw]", extractorSaw)
	}
}

// Finding 2 boundary: body unchanged but the user explicitly clears keywords.
// The empty list must reach the extractor input (so the skip check keeps it
// empty) rather than being replaced by the stored keywords.
func TestDeriveFieldsFromDSL_UnchangedBodyWithClearedKeywords(t *testing.T) {
	var extractorSaw []string
	transform := func(ck map[string]any) {
		if v, ok := ck["keywords"].([]string); ok {
			extractorSaw = v
		}
	}
	svc := editDerivedSvc(t, editDerivedDSL(t), transform, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{
		"content_with_weight": "unchanged body",
		"important_kwd":       []string{},
	}
	existing := map[string]interface{}{
		"content_with_weight": "unchanged body",
		"important_kwd":       []string{"stale-kw"},
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if len(extractorSaw) != 0 {
		t.Fatalf("Extractor saw keywords %v, want empty (user cleared them)", extractorSaw)
	}
}

// F-A: a metadata-only edit on a chunk whose stored derived columns are
// ABSENT (an empty extraction never wrote them) must still feed skip inputs
// to the Extractor. With no keywords/questions/summary key, the real
// Extractor's skip checks miss and an availability toggle needlessly calls the
// LLM (and a chat error would reject the edit). The fixture mirrors the real
// Extractor: it records which fields would be re-derived (key absent).
func TestDeriveFieldsFromDSL_MetadataOnlyEditAbsentTermsSkipExtraction(t *testing.T) {
	wouldExtract := []string{}
	transform := func(ck map[string]any) {
		for _, key := range []string{"keywords", "questions", "summary"} {
			if _, exists := ck[key]; !exists {
				wouldExtract = append(wouldExtract, key)
			}
		}
	}
	svc := editDerivedSvc(t, editDerivedDSL(t), transform, nil, nil)
	doc, kb := editDerivedEntity()
	// No body change; stored derived columns are absent (empty extraction).
	d := map[string]interface{}{"available_int": 0}
	existing := map[string]interface{}{"content_with_weight": "unchanged body"}

	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if len(wouldExtract) != 0 {
		t.Fatalf("fields %v would be re-extracted on a metadata-only edit with absent stored terms; skip inputs are required", wouldExtract)
	}
}

// F-B: when the body changes and the Extractor produces NO replacement for a
// derived field, the stale stored value must be explicitly cleared in the
// update dict (engine updates are partial; omitting a field keeps its old
// value). The stub extractTransform intentionally produces nothing.
func TestDeriveFieldsFromDSL_BodyChangeEmptyExtractionClearsStored(t *testing.T) {
	svc := editDerivedSvc(t, editDerivedDSLFrom(t, chainDSLExtractorAllEnabled), nil, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{"content_with_weight": "brand new body"}
	existing := map[string]interface{}{
		"content_with_weight": "old body",
		"important_kwd":       []string{"stale-kw"},
		"question_kwd":        []string{"stale-q"},
		"summary":             "stale-summary",
		"tag_feas":            map[string]float64{"stale-tag": 3},
		"important_tks":       "old-kw-tokens",
		"question_tks":        "old-q-tokens",
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	// Lists must be cleared to empty, scalars to empty string, tag map empty.
	if got := stringListValue(d["important_kwd"]); len(got) != 0 {
		t.Errorf("important_kwd = %v, want cleared", got)
	}
	if got := stringListValue(d["question_kwd"]); len(got) != 0 {
		t.Errorf("question_kwd = %v, want cleared", got)
	}
	if d["summary"] != "" {
		t.Errorf("summary = %v, want empty", d["summary"])
	}
	if feas, ok := d["tag_feas"].(map[string]float64); !ok || len(feas) != 0 {
		t.Errorf("tag_feas = %#v, want empty map", d["tag_feas"])
	}
	if d["important_tks"] != "" || d["question_tks"] != "" {
		t.Errorf("token columns = %v/%v, want both empty", d["important_tks"], d["question_tks"])
	}
}

// F-B adversarial (coupled field pair: only one explicitly edited): when the
// body changes and extraction is empty, a user-supplied keyword must survive
// the clear while the other (un-supplied) fields are still cleared.
func TestDeriveFieldsFromDSL_BodyChangeEmptyExtractionPreservesUserEdit(t *testing.T) {
	svc := editDerivedSvc(t, editDerivedDSLFrom(t, chainDSLExtractorAllEnabled), nil, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{
		"content_with_weight": "brand new body",
		"important_kwd":       []string{"user-kw"},
	}
	existing := map[string]interface{}{
		"content_with_weight": "old body",
		"important_kwd":       []string{"stale-kw"},
		"question_kwd":        []string{"stale-q"},
		"summary":             "stale-summary",
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if got := stringListValue(d["important_kwd"]); len(got) != 1 || got[0] != "user-kw" {
		t.Errorf("important_kwd = %v, want preserved [user-kw]", got)
	}
	if got := stringListValue(d["question_kwd"]); len(got) != 0 {
		t.Errorf("question_kwd = %v, want cleared", got)
	}
	if d["summary"] != "" {
		t.Errorf("summary = %v, want empty", d["summary"])
	}
}

// F-B boundary: a metadata-only edit must NOT write any clear values (that
// would wipe stored fields the user did not touch).
func TestDeriveFieldsFromDSL_MetadataOnlyEditWritesNoClears(t *testing.T) {
	svc := editDerivedSvc(t, editDerivedDSL(t), nil, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{"available_int": 0}
	existing := map[string]interface{}{
		"content_with_weight": "unchanged body",
		"important_kwd":       []string{"stored-kw"},
		"question_kwd":        []string{"stored-q"},
		"summary":             "stored-summary",
		"tag_feas":            map[string]float64{"stored-tag": 3},
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	// Copyback may write the unchanged stored value back, but must never write
	// a clear (empty) value on a metadata-only edit.
	for _, key := range []string{"important_kwd", "question_kwd"} {
		if v, exists := d[key]; exists && len(stringListValue(v)) == 0 {
			t.Errorf("metadata-only edit cleared %q: %#v", key, v)
		}
	}
	if v, exists := d["summary"]; exists && v == "" {
		t.Error("metadata-only edit cleared summary")
	}
	if v, exists := d["tag_feas"]; exists {
		if feas, ok := v.(map[string]float64); ok && len(feas) == 0 {
			t.Error("metadata-only edit cleared tag_feas")
		}
	}
}

// F-A/F-B interaction: skip inputs added for an absent-column metadata-only
// edit must stay in the component row only. They must not leak through
// copyback into d as engine writes (that would clear stored fields on a body-
// unchanged edit).
func TestDeriveFieldsFromDSL_AbsentTermsMetadataOnlyWritesNoClears(t *testing.T) {
	svc := editDerivedSvc(t, editDerivedDSL(t), nil, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{"available_int": 0}
	existing := map[string]interface{}{"content_with_weight": "unchanged body"} // all derived columns absent

	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	for _, key := range []string{"important_kwd", "question_kwd"} {
		if v, exists := d[key]; exists && len(stringListValue(v)) == 0 {
			t.Errorf("skip input leaked into d as a clear for %q: %#v", key, v)
		}
	}
	if v, exists := d["summary"]; exists && v == "" {
		t.Errorf("skip input leaked into d as a clear for summary: %#v", v)
	}
}

// R1: a metadata-only edit (body unchanged, no derived field submitted) must
// skip the post-chunker entirely. The stored derived values are still valid;
// running Extractor/Tokenizer would make a needless LLM call and could let the
// tagger overwrite a previous manual tag edit.
func TestDeriveFieldsFromDSL_MetadataOnlySkipsPostChunker(t *testing.T) {
	extractCalls, tokenCalls := 0, 0
	svc := editDerivedSvc(t, editDerivedDSL(t),
		func(map[string]any) { extractCalls++ },
		func(map[string]any) { tokenCalls++ },
		nil,
	)
	doc, kb := editDerivedEntity()
	// content_with_weight is always present in d (filled with stored value).
	d := map[string]interface{}{"content_with_weight": "unchanged body", "available_int": 0}
	existing := map[string]interface{}{
		"content_with_weight": "unchanged body",
		"important_kwd":       []string{"stored-kw"},
		"q_3_vec":             []float64{1, 2, 3},
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if extractCalls != 0 || tokenCalls != 0 {
		t.Fatalf("post-chunker ran on metadata-only edit: extract=%d token=%d", extractCalls, tokenCalls)
	}
}

// R2 adversarial (coupled: explicit derived edit alongside unchanged body): an
// explicitly edited keyword with no body change MUST still run the post-chunker
// so its token column is refreshed.
func TestDeriveFieldsFromDSL_ExplicitKeywordEditRunsPostChunker(t *testing.T) {
	extractCalls := 0
	svc := editDerivedSvc(t, editDerivedDSL(t),
		func(map[string]any) { extractCalls++ },
		nil,
		nil,
	)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{
		"content_with_weight": "unchanged body",
		"important_kwd":       []string{"user-kw"},
	}
	existing := map[string]interface{}{"content_with_weight": "unchanged body"}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if extractCalls != 1 {
		t.Fatalf("post-chunker extract calls = %d, want 1 for explicit keyword edit", extractCalls)
	}
}

// R3 adversarial (field category): editing only an engine-owned field with no
// body change must skip the post-chunker (tag_kwd is not a derived column).
func TestDeriveFieldsFromDSL_EngineOwnedEditSkipsPostChunker(t *testing.T) {
	extractCalls := 0
	svc := editDerivedSvc(t, editDerivedDSL(t),
		func(map[string]any) { extractCalls++ },
		nil,
		nil,
	)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{
		"content_with_weight": "unchanged body",
		"tag_kwd":             []string{"new-tag"},
	}
	existing := map[string]interface{}{"content_with_weight": "unchanged body"}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if extractCalls != 0 {
		t.Fatalf("post-chunker ran for engine-owned edit: extract=%d", extractCalls)
	}
}

// R5 (AddChunk shape): a brand-new chunk (existing=nil) with content must NOT
// be skipped — it needs full derivation (tokens/vector) before insert.
func TestDeriveFieldsFromDSL_NilExistingRunsPostChunker(t *testing.T) {
	extractCalls := 0
	svc := editDerivedSvc(t, editDerivedDSL(t),
		func(map[string]any) { extractCalls++ },
		nil,
		nil,
	)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{
		"content_with_weight": "brand new body",
		"important_kwd":       []string{},
		"question_kwd":        []string{},
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, nil); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if extractCalls != 1 {
		t.Fatalf("post-chunker extract calls = %d, want 1 for a new chunk", extractCalls)
	}
}

// chainDSLExtractorAllDisabled mirrors an Extractor present but with every
// extraction phase turned off (keywords.top_n=0 etc.), the shape that failed
// CI's TestChunkLifecycle: PATCH changes the body, the Extractor produces no
// terms, and the omitted keyword/question/tag lists must survive.
// chainDSLExtractorAllEnabled has every extraction phase on. Used by tests
// that verify empty-result clearing of enabled phases (the F-B scenario).
const chainDSLExtractorAllEnabled = `{
  "components": {
    "File": {"upstream": [], "downstream": ["Parser:p"], "obj": {"component_name": "File", "params": {}}},
    "Parser:p": {"upstream": ["File"], "downstream": ["GeneralChunker:c"], "obj": {"component_name": "Parser", "params": {}}},
    "GeneralChunker:c": {"upstream": ["Parser:p"], "downstream": ["Extractor:e"], "obj": {"component_name": "GeneralChunker", "params": {}}},
    "Extractor:e": {"upstream": ["GeneralChunker:c"], "downstream": ["Tokenizer:t"], "obj": {"component_name": "Extractor", "params": {"keywords": {"top_n": 5}, "questions": {"top_n": 5}, "summary": {"enabled": true}, "tags": {"top_n": 5}}}},
    "Tokenizer:t": {"upstream": ["Extractor:e"], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {"fields": ["text"]}}}
  }
}`

const chainDSLExtractorAllDisabled = `{
  "components": {
    "File": {"upstream": [], "downstream": ["Parser:p"], "obj": {"component_name": "File", "params": {}}},
    "Parser:p": {"upstream": ["File"], "downstream": ["GeneralChunker:c"], "obj": {"component_name": "Parser", "params": {}}},
    "GeneralChunker:c": {"upstream": ["Parser:p"], "downstream": ["Extractor:e"], "obj": {"component_name": "GeneralChunker", "params": {}}},
    "Extractor:e": {"upstream": ["GeneralChunker:c"], "downstream": ["Tokenizer:t"], "obj": {"component_name": "Extractor", "params": {"keywords": {"top_n": 0}, "questions": {"top_n": 0}, "summary": {"enabled": false}, "tags": {"top_n": 0}}}},
    "Tokenizer:t": {"upstream": ["Extractor:e"], "downstream": [], "obj": {"component_name": "Tokenizer", "params": {"fields": ["text"]}}}
  }
}`

func editDerivedDSLFrom(t *testing.T, raw string) []byte {
	t.Helper()
	b, err := json.Marshal(dslFromJSON(t, raw))
	if err != nil {
		t.Fatalf("marshal DSL: %v", err)
	}
	return b
}

// R1 (CI failure): body changed, omitted lists, Extractor phases all disabled
// -> stored keywords/questions/tags must survive (no clear values in d).
func TestDeriveFieldsFromDSL_DisabledPhasesKeepOmittedLists(t *testing.T) {
	svc := editDerivedSvc(t, editDerivedDSLFrom(t, chainDSLExtractorAllDisabled), nil, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{"content_with_weight": "The updated content must also persist."}
	existing := map[string]interface{}{
		"content_with_weight": "old body",
		"important_kwd":       []string{"lifecycle"},
		"question_kwd":        []string{"What must persist?"},
		"tag_kwd":             []string{"contract"},
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	for _, key := range []string{"important_kwd", "question_kwd", "tag_feas"} {
		if _, exists := d[key]; exists {
			t.Errorf("disabled phase wrote clear value for %q: %#v (omitted lists must survive)", key, d[key])
		}
	}
}

// R3 (no Extractor node, qa/table template): body changed, manual tag values,
// no Extractor -> no clear values (manual values must survive).
func TestDeriveFieldsFromDSL_NoExtractorKeepsOmittedLists(t *testing.T) {
	svc := editDerivedSvc(t, editDerivedDSLFrom(t, chainDSLNoExtractor), nil, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{"content_with_weight": "new body"}
	existing := map[string]interface{}{
		"content_with_weight": "old body",
		"important_kwd":       []string{"manual-kw"},
		"tag_feas":            map[string]float64{"manual-tag": 3},
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	for _, key := range []string{"important_kwd", "tag_feas"} {
		if _, exists := d[key]; exists {
			t.Errorf("no-Extractor pipeline wrote clear for %q: %#v", key, d[key])
		}
	}
}

// R2 adversarial (enabled phase, empty result): keywords enabled (top_n=5),
// body changed, no extraction output -> MUST still clear important_kwd so the
// old body's keyword stops ranking. Guards the original F-B fix.
func TestDeriveFieldsFromDSL_EnabledPhaseEmptyResultStillClears(t *testing.T) {
	svc := editDerivedSvc(t, editDerivedDSL(t), nil, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{"content_with_weight": "new body"}
	existing := map[string]interface{}{
		"content_with_weight": "old body",
		"important_kwd":       []string{"stale-kw"},
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if got, exists := d["important_kwd"]; !exists || len(stringListValue(got)) != 0 {
		t.Errorf("important_kwd = %#v (present=%v), want cleared for enabled phase with empty result", got, exists)
	}
}

// R2-fix: summary is pipeline-only (PATCH handler rejects it), not a user
// value. A body change must clear a stored summary even when the summary
// extraction phase is disabled — otherwise the stale summary keeps feeding
// content_ltks on later edits (tokenizer.go:994). The disabled-phase set must
// NOT protect summary.
func TestDeriveFieldsFromDSL_DisabledSummaryStillClearedOnBodyChange(t *testing.T) {
	svc := editDerivedSvc(t, editDerivedDSLFrom(t, chainDSLExtractorAllDisabled), nil, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{"content_with_weight": "brand new body"}
	existing := map[string]interface{}{
		"content_with_weight": "old body",
		"summary":             "summary of the old body",
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if v, exists := d["summary"]; !exists || v != "" {
		t.Errorf("summary = %#v (present=%v), want empty clear on body change even when phase disabled", v, exists)
	}
}

// R2-fix: stale engine vector must be cleared by writing null (not by
// omitting the key). The clear loop must iterate the engine row (existing),
// which carries q_<dim>_vec, not the update dict d (which has no vector key
// on an edit).
func TestDeriveFieldsFromDSL_BodyChangeWritesNullVector(t *testing.T) {
	svc := editDerivedSvc(t, editDerivedDSL(t), nil, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{"content_with_weight": "brand new body"}
	existing := map[string]interface{}{
		"content_with_weight": "old body",
		"q_3_vec":             []float64{1, 2, 3},
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	v, exists := d["q_3_vec"]
	if !exists {
		t.Fatal("q_3_vec absent from d; stale engine vector must be explicitly cleared with null")
	}
	if v != nil {
		t.Fatalf("q_3_vec = %#v, want nil (null clear)", v)
	}
}

// R5: a keyword-only edit on an unchanged body must NOT overwrite a previously
// manual tag_feas. The stub's extractTransform simulates the tagger producing
// a fresh tag; the regenerated value must not land in d (the user did not
// submit tag_feas, so it is a keep field).
func TestDeriveFieldsFromDSL_KeywordOnlyEditKeepsManualTag(t *testing.T) {
	svc := editDerivedSvc(t, editDerivedDSL(t), func(ck map[string]any) {
		ck["tag_feas"] = map[string]float64{"auto-tag": 9}
	}, nil, nil)
	doc, kb := editDerivedEntity()
	d := map[string]interface{}{"content_with_weight": "unchanged body", "important_kwd": []string{"new-kw"}}
	existing := map[string]interface{}{
		"content_with_weight": "unchanged body",
		"tag_feas":            map[string]float64{"manual-tag": 5},
	}
	if err := svc.deriveFieldsFromDSL(context.Background(), doc, kb, "English", d, existing); err != nil {
		t.Fatalf("deriveFieldsFromDSL: %v", err)
	}
	if _, exists := d["tag_feas"]; exists {
		t.Errorf("tagger overwrote manual tag_feas on a keyword-only edit: %#v", d["tag_feas"])
	}
}

func TestEditChunkExtra(t *testing.T) {
	for _, tc := range []struct {
		name         string
		image, embed bool
	}{
		{"text", false, true},
		{"image", true, true},
		{"no vector", false, false},
		{"image without vector", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, kb := editDerivedEntity()
			extra := types.MergeChunkEmbeddingInput(map[string]any{"source": "keep", "layout": "sheet"}, types.ChunkEmbeddingInput{Title: "old", Fields: []string{"text"}})
			existing := map[string]any{"content_with_weight": "old", "extra": extra}
			if tc.image {
				if err := entity.SetChunkImageRefs(existing, []entity.ChunkImageRef{{ImageID: "kb-1-x", TextOffset: 1}}); err != nil {
					t.Fatal(err)
				}
			}
			d := map[string]any{}
			content := "edited"
			if err := applyChunkContentEdit(existing, d, &content); err != nil {
				t.Fatal(err)
			}
			svc := editDerivedSvc(t, editDerivedDSL(t), nil, func(m map[string]any) {
				if tc.embed {
					in, _ := m["extra"].(map[string]any)
					m["extra"] = types.MergeChunkEmbeddingInput(in, types.ChunkEmbeddingInput{Title: "fresh", Fields: []string{"text"}})
					m["q_1_vec"] = []float64{1}
				}
			}, nil)
			if err := svc.deriveFieldsFromDSL(t.Context(), doc, kb, "English", d, existing); err != nil {
				t.Fatal(err)
			}
			checkChunkExtraEdit(t, existing, d, tc.image, tc.embed)
		})
	}
}

func checkChunkExtraEdit(t *testing.T, existing, d map[string]any, image, embed bool) {
	t.Helper()
	got, _ := d["extra"].(map[string]any)
	if got["source"] != "keep" || got["layout"] != "sheet" {
		t.Fatalf("lost metadata: %v", got)
	}
	input, err := types.ReadChunkEmbeddingInput(got)
	if err != nil || (input != nil) != embed || input != nil && input.Title != "fresh" {
		t.Fatalf("embedding input = %v, err = %v", input, err)
	}
	if image {
		refs := entity.StoredChunkImageRefs(d)
		before := entity.StoredChunkImageRefs(existing)
		if len(before) != 1 || len(refs) != 1 || refs[0].TextOffset != 6 || before[0].TextOffset != 1 {
			t.Fatalf("updated refs = %v", refs)
		}
	}
	if old, err := types.ReadChunkEmbeddingInput(existing["extra"].(map[string]any)); err != nil || old == nil || old.Title != "old" {
		t.Fatal("original input changed")
	}
}

func TestEditChunkExtraClearsLastSetting(t *testing.T) {
	doc, kb := editDerivedEntity()
	existing := map[string]any{"content_with_weight": "old", "extra": types.MergeChunkEmbeddingInput(nil, types.ChunkEmbeddingInput{Title: "old", Fields: []string{"text"}})}
	update := map[string]any{"content_with_weight": "edited"}
	svc := editDerivedSvc(t, editDerivedDSL(t), nil, nil, nil)
	if err := svc.deriveFieldsFromDSL(t.Context(), doc, kb, "English", update, existing); err != nil {
		t.Fatal(err)
	}
	if extra, ok := update["extra"].(map[string]any); !ok || extra == nil || len(extra) != 0 {
		t.Fatalf("expected explicit empty extra, got %#v", update)
	}
}
