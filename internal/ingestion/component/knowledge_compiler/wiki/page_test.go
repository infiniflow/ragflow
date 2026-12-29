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

package wiki

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"ragflow/internal/ingestion/component/knowledge_compiler/common"
)

func TestParseOutline_Basic(t *testing.T) {
	md := `# Main Title

Preamble paragraph that introduces the page.

## Background

This is the background section.

## Methods

This is the methods section.

### Subsection

Deeper detail.

## Conclusion

Final thoughts.`
	sections := ParseOutline(md)
	if len(sections) != 5 {
		t.Fatalf("ParseOutline produced %d sections, want 5", len(sections))
	}
	titles := []string{"Main Title", "Background", "Methods", "Subsection", "Conclusion"}
	levels := []int{1, 2, 2, 3, 2}
	for i, sec := range sections {
		if sec.Title != titles[i] {
			t.Errorf("section %d title = %q, want %q", i, sec.Title, titles[i])
		}
		if sec.Level != levels[i] {
			t.Errorf("section %d level = %d, want %d", i, sec.Level, levels[i])
		}
		if strings.TrimSpace(sec.Content) == "" {
			t.Errorf("section %d content is empty", i)
		}
	}
}

func TestParseOutline_Empty(t *testing.T) {
	if got := ParseOutline(""); len(got) != 0 {
		t.Fatalf("ParseOutline(\"\") = %d sections, want 0", len(got))
	}
	if got := ParseOutline("   \n\n  \n"); len(got) != 0 {
		t.Fatalf("ParseOutline(whitespace) = %d sections, want 0", len(got))
	}
}

func TestParseOutline_PreambleOnly(t *testing.T) {
	// Markdown with no headings at all: the prose still becomes a synthetic
	// level-0 section so the page body is not silently dropped.
	sections := ParseOutline("Just some prose, no headings here.")
	if len(sections) != 1 {
		t.Fatalf("preamble-only produced %d sections, want 1", len(sections))
	}
	if sections[0].Level != 0 || sections[0].Title != "" {
		t.Errorf("synthetic preamble = level=%d title=%q, want level=0 title=\"\"", sections[0].Level, sections[0].Title)
	}
	if !strings.Contains(sections[0].Content, "Just some prose") {
		t.Errorf("synthetic preamble content missing prose: %q", sections[0].Content)
	}
}

func TestParseOutline_StripsEmphasis(t *testing.T) {
	md := "## **Bold heading**"
	sections := ParseOutline(md)
	if len(sections) != 1 || sections[0].Title != "Bold heading" {
		t.Fatalf("emphasis strip: got %#v, want title \"Bold heading\"", sections)
	}
}

func TestBuildPageProducts_PageAndSections(t *testing.T) {
	md := `# The Page Title

Lead paragraph.

## Section A

A body.

## Section B

B body.

### Subsection B1

Deeper.`
	products := buildPageProducts("t1", "d1", md, []string{"c1", "c2"})
	if len(products) < 2 {
		t.Fatalf("buildPageProducts = %d products, want page + 3 sections (>= 4)", len(products))
	}
	// First must be the page itself.
	page := products[0]
	if kind, _ := page.Meta["kind"].(string); kind != "page" {
		t.Fatalf("products[0].kind = %q, want \"page\"", page.Meta["kind"])
	}
	if title, _ := page.Meta["title"].(string); title != "The Page Title" {
		t.Errorf("page title = %q, want \"The Page Title\"", title)
	}
	if slug, _ := page.Meta["slug"].(string); slug != "the-page-title" {
		t.Errorf("page slug = %q, want \"the-page-title\"", slug)
	}
	if ids, _ := page.Meta["source_chunk_ids"].([]string); len(ids) != 2 {
		t.Errorf("page source_chunk_ids = %#v, want 2 ids", page.Meta["source_chunk_ids"])
	}
	// Sections are linked via parent_id = page.ID.
	for i, p := range products[1:] {
		if p.ParentID != page.ID {
			t.Errorf("section[%d].parent_id = %q, want %q", i, p.ParentID, page.ID)
		}
		if kind, _ := p.Meta["kind"].(string); kind != "section" {
			t.Errorf("section[%d].kind = %q, want \"section\"", i, p.Meta["kind"])
		}
		if _, has := p.Meta["section_level"]; !has {
			t.Errorf("section[%d] missing section_level meta", i)
		}
		if ids, _ := p.Meta["source_chunk_ids"].([]string); len(ids) != 2 {
			t.Errorf("section[%d] source_chunk_ids = %#v, want 2 ids", i, p.Meta["source_chunk_ids"])
		}
		if strings.TrimSpace(p.Content) == "" {
			t.Errorf("section[%d] content is empty", i)
		}
	}
}

func TestBuildPageProducts_NoSections(t *testing.T) {
	// A page that contains only preamble: still emits a page product, with
	// zero section children (the preamble is rolled into the page summary).
	products := buildPageProducts("t1", "d1", "Just prose, no headings.", []string{"c1"})
	if len(products) != 1 {
		t.Fatalf("preamble-only page = %d products, want 1", len(products))
	}
	if kind, _ := products[0].Meta["kind"].(string); kind != "page" {
		t.Errorf("kind = %q, want page", products[0].Meta["kind"])
	}
}

func TestBuildPageProducts_StableIDs(t *testing.T) {
	md := "# Title\n\n## A\n\nbody\n"
	first := buildPageProducts("t1", "d1", md, []string{"c1"})
	second := buildPageProducts("t1", "d1", md, []string{"c1"})
	if len(first) != len(second) {
		t.Fatalf("length mismatch: %d vs %d", len(first), len(second))
	}
	for i := range first {
		if first[i].ID != second[i].ID {
			t.Errorf("product[%d] id not stable: %q vs %q", i, first[i].ID, second[i].ID)
		}
	}
}

func TestBuildWikiPageProducts_MultiPage(t *testing.T) {
	pages := []wikiPageResult{
		{
			Slug:           "entity/alpha",
			Title:          "Alpha",
			PageType:       "entity",
			ContentRaw:     "# Alpha\n\nSee [[concept/beta]].\n\n## Details\n\nAlpha body.",
			Content:        "# Alpha\n\nSee [Beta](artifact/kb/concept/beta).\n\n## Details\n\nAlpha body.",
			SourceChunkIDs: []string{"c1"},
			SourceDocIDs:   []string{"d1"},
			Outlinks:       []string{"concept/beta"},
		},
		{
			Slug:           "concept/beta",
			Title:          "Beta",
			PageType:       "concept",
			ContentRaw:     "# Beta\n\nBody.",
			Content:        "# Beta\n\nBody.",
			SourceChunkIDs: []string{"c2"},
			SourceDocIDs:   []string{"d1"},
		},
	}
	products := buildWikiPageProducts("t1", "d1", pages)
	if len(products) != 5 {
		t.Fatalf("buildWikiPageProducts = %d products, want 5", len(products))
	}
	page := products[0]
	if kind, _ := page.Meta["kind"].(string); kind != "page" {
		t.Fatalf("page kind = %q, want page", page.Meta["kind"])
	}
	if outlinks, _ := page.Meta["outlinks"].([]string); len(outlinks) != 1 || outlinks[0] != "concept/beta" {
		t.Fatalf("page outlinks = %#v, want concept/beta", page.Meta["outlinks"])
	}
	if ids, _ := page.Meta["source_chunk_ids"].([]string); len(ids) != 1 || ids[0] != "c1" {
		t.Fatalf("page source_chunk_ids = %#v, want c1", page.Meta["source_chunk_ids"])
	}
	if ids, _ := page.Meta["source_doc_ids"].([]string); len(ids) != 1 || ids[0] != "d1" {
		t.Fatalf("page source_doc_ids = %#v, want d1", page.Meta["source_doc_ids"])
	}
}

func dropWikiPageProduct(products []common.Product, slug string) []common.Product {
	surviving := make([]common.Product, 0, len(products))
	for _, product := range products {
		if kind, _ := product.Meta["kind"].(string); kind == "page" && product.Meta["slug"] == slug {
			continue
		}
		surviving = append(surviving, product)
	}
	return surviving
}

func TestRemoveLinksToDroppedWikiPages(t *testing.T) {
	pages := []wikiPageResult{
		{
			Slug:     "concept/身份证",
			Title:    "身份证",
			PageType: "concept",
			Content: "# 身份证\n\n办理需实名[手机号](artifact/kb/concept/手机号)，" +
				"也见[手机号](artifact/kb/entity/手机号)。\n\n## 材料\n\n联系[手机号](artifact/kb/concept/手机号)。\n",
			Outlinks:       []string{"concept/手机号", "entity/手机号"},
			RelatedKBPages: []string{"concept/手机号", "entity/手机号"},
		},
		{Slug: "entity/手机号", Title: "手机号", PageType: "entity", Content: "# 手机号\n\n号码。"},
		{Slug: "concept/手机号", Title: "手机号", PageType: "concept", Content: "# 手机号\n\n概念。"},
	}
	products := buildWikiPageProducts("tenant", "doc-1", pages)
	surviving := dropWikiPageProduct(products, "concept/手机号")

	dropped := droppedWikiPageSlugs(surviving, pages)
	if _, ok := dropped["concept/手机号"]; !ok || len(dropped) != 1 {
		t.Fatalf("dropped slugs = %#v, want only concept/手机号", dropped)
	}
	cleaned := removeLinksToDroppedWikiPages(surviving, dropped, "kb")
	var idCardPage, idCardSection *common.Product
	for i := range cleaned {
		product := &cleaned[i]
		kind, _ := product.Meta["kind"].(string)
		if kind == "page" && product.Meta["slug"] == "concept/身份证" {
			idCardPage = product
		}
		if kind == "section" && product.Meta["page_slug"] == "concept/身份证" {
			idCardSection = product
		}
	}
	if idCardPage == nil || idCardSection == nil {
		t.Fatalf("missing surviving page/section products: page=%v section=%v", idCardPage, idCardSection)
	}
	if strings.Contains(idCardPage.Content, "artifact/kb/concept/手机号") {
		t.Fatalf("dead concept link survived in page content: %q", idCardPage.Content)
	}
	if !strings.Contains(idCardPage.Content, "办理需实名手机号") || !strings.Contains(idCardPage.Content, "(artifact/kb/entity/手机号)") {
		t.Fatalf("page content should keep the label and the surviving entity link: %q", idCardPage.Content)
	}
	if strings.Contains(idCardSection.Content, "artifact/kb/concept/手机号") {
		t.Fatalf("dead concept link survived in section content: %q", idCardSection.Content)
	}
	for _, field := range []string{"outlinks", "related_kb_pages"} {
		got, _ := idCardPage.Meta[field].([]string)
		if len(got) != 1 || got[0] != "entity/手机号" {
			t.Fatalf("page meta[%s] = %#v, want only entity/手机号", field, got)
		}
	}
}

func TestRemoveLinksKeepsLinkToSurvivingPageWithSameSlug(t *testing.T) {
	pages := []wikiPageResult{
		{
			Slug:     "entity/身份证",
			Title:    "身份证",
			PageType: "entity",
			Content:  "See [手机号](artifact/kb/entity/手机号) and [手机号](artifact/kb/concept/手机号).",
			Outlinks: []string{"entity/手机号", "concept/手机号"},
		},
		{Slug: "entity/手机号", Title: "手机号", PageType: "entity", Content: "# 手机号"},
		{Slug: "concept/手机号", Title: "手机号", PageType: "concept", Content: "# 手机号"},
	}
	products := buildWikiPageProducts("tenant", "doc-1", pages)
	surviving := dropWikiPageProduct(products, "concept/手机号")
	dropped := droppedWikiPageSlugs(surviving, pages)
	if len(dropped) != 1 {
		t.Fatalf("dropped slugs = %#v, want one dropped page so cleanup runs", dropped)
	}
	cleaned := removeLinksToDroppedWikiPages(surviving, dropped, "kb")
	for _, product := range cleaned {
		if kind, _ := product.Meta["kind"].(string); kind == "page" && product.Meta["slug"] == "entity/身份证" {
			if !strings.Contains(product.Content, "(artifact/kb/entity/手机号)") {
				t.Fatalf("link to a surviving page must not be stripped: %q", product.Content)
			}
			if strings.Contains(product.Content, "artifact/kb/concept/手机号") {
				t.Fatalf("dropped page link must be stripped: %q", product.Content)
			}
		}
	}
}

func TestRemoveLinksKeepsHistoricallyIndexedPage(t *testing.T) {
	pages := []wikiPageResult{
		{
			Slug:     "concept/身份证",
			Title:    "身份证",
			PageType: "concept",
			Content:  "见[手机号](artifact/kb/concept/手机号)。",
			Outlinks: []string{"concept/手机号"},
		},
		{Slug: "concept/手机号", Title: "手机号", PageType: "concept", Content: "# 手机号\n\n概念。"},
	}
	products := buildWikiPageProducts("tenant", "doc-1", pages)
	surviving := dropWikiPageProduct(products, "concept/手机号")
	dropped := droppedWikiPageSlugs(surviving, pages)
	if len(dropped) != 1 {
		t.Fatalf("dropped slugs before historical lookup = %#v, want one", dropped)
	}
	deps := common.Deps{WikiPages: wikiStoreStub{slugHit: &common.WikiPageCandidate{Slug: "concept/手机号", Title: "手机号"}}}
	dropped = filterHistoricallyIndexedWikiPageSlugs(context.Background(), deps, "tenant", "kb", dropped)
	if len(dropped) != 0 {
		t.Fatalf("historically indexed slug must not be treated as dropped: %#v", dropped)
	}
	cleaned := removeLinksToDroppedWikiPages(surviving, dropped, "kb")
	for _, product := range cleaned {
		if kind, _ := product.Meta["kind"].(string); kind == "page" && product.Meta["slug"] == "concept/身份证" {
			if !strings.Contains(product.Content, "(artifact/kb/concept/手机号)") {
				t.Fatalf("link to historically indexed page must not be stripped: %q", product.Content)
			}
			if links, _ := product.Meta["outlinks"].([]string); len(links) != 1 || links[0] != "concept/手机号" {
				t.Fatalf("outlinks to historically indexed page = %#v, want unchanged", links)
			}
		}
	}
}

func TestUnlinkDeadWikiMarkdownLinksIgnoresUnrelatedTargets(t *testing.T) {
	dropped := map[string]struct{}{"concept/手机号": {}, "concept/beta": {}}
	cases := []struct {
		name    string
		content string
		want    string
	}{
		{
			name:    "external link untouched",
			content: "[官网](https://example.com/a)",
			want:    "[官网](https://example.com/a)",
		},
		{
			name:    "other dataset untouched",
			content: "[手机号](artifact/other-kb/concept/手机号)",
			want:    "[手机号](artifact/other-kb/concept/手机号)",
		},
		{
			name:    "plain kb path form unlinked",
			content: "[手机号](kb/concept/手机号)",
			want:    "手机号",
		},
		{
			name:    "percent-encoded artifact target unlinked",
			content: "[手机号](artifact/kb/concept/手机%E5%8F%B7)",
			want:    "手机号",
		},
		{
			name:    "flat label target unlinked",
			content: "See [Beta](artifact/kb/concept/beta).",
			want:    "See Beta.",
		},
		{
			name:    "bracketed label target unlinked",
			content: "See [Beta [v1]](artifact/kb/concept/beta).",
			want:    "See Beta [v1].",
		},
		{
			name:    "empty content",
			content: "  ",
			want:    "  ",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := unlinkDeadWikiMarkdownLinks(tc.content, "kb", dropped); got != tc.want {
				t.Fatalf("unlinkDeadWikiMarkdownLinks(%q) = %q, want %q", tc.content, got, tc.want)
			}
		})
	}
}

func TestTransformWikiLinks(t *testing.T) {
	rendered, outlinks := transformWikiLinks(
		"See [[concept/beta|Beta]] and [[entity/alpha]]. Also [Beta](artifact/kb/concept/beta).",
		"kb",
		map[string]string{"entity/alpha": "Alpha", "concept/beta": "Beta"},
		map[string]string{"entity/alpha": "entity", "concept/beta": "concept"},
	)
	if !strings.Contains(rendered, "(artifact/kb/concept/beta)") || !strings.Contains(rendered, "(artifact/kb/entity/alpha)") {
		t.Fatalf("rendered links not rewritten: %q", rendered)
	}
	if len(outlinks) != 2 {
		t.Fatalf("outlinks = %#v, want 2 unique slugs", outlinks)
	}
}

func TestTransformWikiLinksBareSlugGetsPageType(t *testing.T) {
	// A bare wikilink (no page_type prefix) resolves its page_type from the
	// plan map so the rendered link is clickable by the frontend parser.
	rendered, outlinks := transformWikiLinks(
		"See [[董卓]] and [[刘备|Liu Bei]].",
		"kb",
		map[string]string{"董卓": "董卓", "刘备": "刘备"},
		map[string]string{"董卓": "entity", "刘备": "entity"},
	)
	if !strings.Contains(rendered, "(artifact/kb/entity/董卓)") {
		t.Fatalf("bare slug link missing page_type: %q", rendered)
	}
	if !strings.Contains(rendered, "(artifact/kb/entity/刘备)") {
		t.Fatalf("bare slug link missing page_type: %q", rendered)
	}
	if len(outlinks) != 2 {
		t.Fatalf("outlinks = %#v, want 2", outlinks)
	}
}

func TestSlugify(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Hello World", "hello-world"},
		{"  Trim Me  ", "trim-me"},
		{"Punctuation!@#Stripped", "punctuationstripped"},
		{"", "page"},
		// Non-ASCII (CJK) letters are preserved (M17), so the slug keeps the
		// Chinese characters and the trailing ASCII word.
		{"中文 title", "中文-title"},
		{"a-b-c", "a-b-c"},
		// Punctuation-only title yields a hash fallback, not the bare "page".
		{"!@#", "page-8b024aa5"},
	}
	for _, c := range cases {
		if got := slugify(c.in); got != c.want {
			t.Errorf("slugify(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestFirstParagraph_TruncationDoesNotSplitUTF8(t *testing.T) {
	// 299 ASCII bytes + a 3-byte rune straddling the 300-byte cap.
	md := strings.Repeat("a", 299) + "中" + "tail"
	got := firstParagraph(md)
	if !utf8.ValidString(got) {
		t.Fatalf("firstParagraph returned invalid UTF-8: %q", got)
	}
	if len(got) != 299 {
		t.Fatalf("len = %d, want 299 (rune dropped whole, not split)", len(got))
	}
	// ASCII truncation is unchanged.
	if got := firstParagraph(strings.Repeat("a", 400)); len(got) != 300 {
		t.Fatalf("ASCII len = %d, want 300", len(got))
	}
	// A rune ending exactly at the cap is kept.
	md = strings.Repeat("a", 297) + "中" + "tail"
	if got := firstParagraph(md); len(got) != 300 || !utf8.ValidString(got) {
		t.Fatalf("exact-boundary len = %d valid=%v, want 300/true", len(got), utf8.ValidString(got))
	}
}
