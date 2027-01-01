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

package service

import (
	"math"
	models "ragflow/internal/entity/models"
	"strings"
	"testing"

	"ragflow/internal/entity"
	"ragflow/internal/tokenizer"
)

func rerankTestRows(contents ...string) []*memoryFusionScore {
	rows := make([]*memoryFusionScore, 0, len(contents))
	for index, content := range contents {
		rows = append(rows, &memoryFusionScore{
			Row: map[string]interface{}{
				"id":      memoryStringParam(int64(index + 1)),
				"content": content,
			},
			Score: 1 / float64(index+1),
		})
	}
	return rows
}

// TestOrderMemoryRerankSortsByRelevanceAndKeepsLowRows pins the ordering
// contract: judged rows are ranked by probability, not by the fused score they
// arrived with, and a row under the relevance floor follows instead of being
// dropped — the judge ranks the page, it does not decide what exists.
func TestOrderMemoryRerankSortsByRelevanceAndKeepsLowRows(t *testing.T) {
	rows := rerankTestRows("weak", "strong", "irrelevant")
	ordered := orderMemoryRerank(rows, []float64{0.45, 0.90, 0.05}, []bool{true, true, true})

	if len(ordered) != 3 {
		t.Fatalf("kept %d rows, want all 3", len(ordered))
	}
	if ordered[0].Row["content"] != "strong" || ordered[1].Row["content"] != "weak" || ordered[2].Row["content"] != "irrelevant" {
		t.Fatalf("order = %v,%v,%v", ordered[0].Row["content"], ordered[1].Row["content"], ordered[2].Row["content"])
	}
	if !ordered[0].Reranked || ordered[0].RerankScore != 0.90 {
		t.Fatalf("rerank score not recorded: %+v", ordered[0])
	}
}

// TestOrderMemoryRerankKeepsTheFusedOrderOnATie pins the tie rule: when the
// judge cannot separate two rows, the order the recall arms fused them in is
// kept. Breaking the tie by recency moved whole pages onto "newest first",
// which replaced a topical ranking with a date sort — recency still nudges near
// ties, but in applyMemoryRowBoosts, after the rerank.
func TestOrderMemoryRerankKeepsTheFusedOrderOnATie(t *testing.T) {
	rows := []*memoryFusionScore{
		{Row: map[string]interface{}{"content": "8 conditional probability problems", "valid_at": "2024-02-15 00:00:00"}},
		{Row: map[string]interface{}{"content": "12 conditional probability problems", "valid_at": "2024-04-05 00:00:00"}},
	}
	ordered := orderMemoryRerank(rows, []float64{0.82, 0.80}, []bool{true, true})
	if ordered[0].Row["content"] != "8 conditional probability problems" {
		t.Fatalf("a near tie dropped the fused order: %v", ordered[0].Row["content"])
	}

	clear := []*memoryFusionScore{
		{Row: map[string]interface{}{"content": "old but on point", "valid_at": "2024-02-15 00:00:00"}},
		{Row: map[string]interface{}{"content": "new but off point", "valid_at": "2024-04-05 00:00:00"}},
	}
	ordered = orderMemoryRerank(clear, []float64{0.90, 0.40}, []bool{true, true})
	if ordered[0].Row["content"] != "old but on point" {
		t.Fatalf("time overrode a clear relevance gap: %v", ordered[0].Row["content"])
	}
}

// TestOrderMemoryRerankKeepsUnjudgedRows pins the fail-open rule: a row the judge
// never ruled on is kept, after the judged ones, in the order fusion produced.
func TestOrderMemoryRerankKeepsUnjudgedRows(t *testing.T) {
	rows := rerankTestRows("kept", "never judged", "also never judged")
	ordered := orderMemoryRerank(rows, []float64{0.80, 0, 0}, []bool{true, false, false})

	if len(ordered) != 3 {
		t.Fatalf("kept %d rows, want 3", len(ordered))
	}
	if ordered[0].Row["content"] != "kept" {
		t.Fatalf("judged row is not first: %v", ordered[0].Row["content"])
	}
	if ordered[1].Row["content"] != "never judged" || ordered[2].Row["content"] != "also never judged" {
		t.Fatalf("unjudged rows lost their fused order: %v,%v", ordered[1].Row["content"], ordered[2].Row["content"])
	}
	if ordered[1].Reranked {
		t.Fatal("an unjudged row must not be marked reranked")
	}
}

// TestOrderMemoryRerankCollapsesDuplicateStatements keeps the page from showing
// the same sentence twice just because two rows stored it.
func TestOrderMemoryRerankCollapsesDuplicateStatements(t *testing.T) {
	rows := rerankTestRows("Alice leads infrastructure", "alice  LEADS infrastructure")
	ordered := orderMemoryRerank(rows, []float64{0.6, 0.9}, []bool{true, true})

	if len(ordered) != 1 {
		t.Fatalf("kept %d rows, want the duplicate collapsed", len(ordered))
	}
	if ordered[0].RerankScore != 0.9 {
		t.Fatalf("kept the lower-scoring duplicate: %v", ordered[0].RerankScore)
	}
}

// TestOrderMemoryRerankNeverEmptiesThePage pins the low side: when the judge
// dislikes every row, they all still come back, best first, rather than an empty
// page.
func TestOrderMemoryRerankNeverEmptiesThePage(t *testing.T) {
	rows := rerankTestRows("one", "two")
	ordered := orderMemoryRerank(rows, []float64{0.1, 0.2}, []bool{true, true})

	if len(ordered) != 2 {
		t.Fatalf("kept %d rows, want both", len(ordered))
	}
	if ordered[0].Row["content"] != "two" || ordered[1].Row["content"] != "one" {
		t.Fatalf("order = %v,%v, want the higher probability first", ordered[0].Row["content"], ordered[1].Row["content"])
	}
}

func chronologyTestRow(id, session, validAt, content string, score float64, reranked bool, rerankScore float64) *memoryFusionScore {
	return &memoryFusionScore{
		Row: map[string]interface{}{
			"id":         id,
			"session_id": session,
			"valid_at":   validAt,
			"content":    content,
		},
		Score:       score,
		Reranked:    reranked,
		RerankScore: rerankScore,
	}
}

func TestGroupMemoryPageByChronologyPrefersRerankedBuckets(t *testing.T) {
	rows := []*memoryFusionScore{
		chronologyTestRow("a-late", "session-a", "2024-04-25 10:00:00", "a-late", 0.2, true, 0.85),
		chronologyTestRow("b", "session-b", "2024-04-25 10:00:00", "b", 0.3, true, 0.91),
		chronologyTestRow("c", "session-c", "2024-04-25 10:00:00", "c", 1.0, false, 0),
		chronologyTestRow("a-early", "session-a", "2024-04-25 09:00:00", "a-early", 0.99, false, 0),
	}
	grouped := groupMemoryPageByChronology(rows, len(rows))
	got := make([]string, 0, len(grouped))
	for _, row := range grouped {
		got = append(got, row.Row["content"].(string))
	}
	want := []string{"b", "a-early", "a-late", "c"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestGroupMemoryPageByChronologyOrdersNegativeRerankScores(t *testing.T) {
	rows := []*memoryFusionScore{
		chronologyTestRow("n1-low", "session-n1", "2024-04-25 09:00:00", "n1-low", 0.1, true, -0.8),
		chronologyTestRow("n2", "session-n2", "2024-04-25 09:00:00", "n2", 0.2, true, -0.5),
		chronologyTestRow("unreranked", "session-u", "2024-04-25 09:00:00", "unreranked", 1.0, false, 0),
		chronologyTestRow("n1-high", "session-n1", "2024-04-25 10:00:00", "n1-high", 0.3, true, -0.2),
		chronologyTestRow("tail", "session-t", "2024-04-25 11:00:00", "tail", 2.0, false, 0),
	}
	grouped := groupMemoryPageByChronology(rows, len(rows)-1)
	got := make([]string, 0, len(grouped))
	for _, row := range grouped {
		got = append(got, row.Row["content"].(string))
	}
	want := []string{"n1-low", "n1-high", "n2", "unreranked", "tail"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestGroupMemoryPageByChronologyKeepsFusedScoreWhenUnreranked(t *testing.T) {
	rows := []*memoryFusionScore{
		chronologyTestRow("low", "session-a", "2024-04-25 09:00:00", "low", 0.4, false, 0),
		chronologyTestRow("high", "session-b", "2024-04-25 09:00:00", "high", 1.0, false, 0),
		chronologyTestRow("tie-b", "session-b2", "2024-04-25 09:00:00", "tie-b", 0.9, false, 0),
		chronologyTestRow("tie-a", "session-a2", "2024-04-25 09:00:00", "tie-a", 0.9, false, 0),
	}
	grouped := groupMemoryPageByChronology(rows, len(rows))
	got := make([]string, 0, len(grouped))
	for _, row := range grouped {
		got = append(got, row.Row["content"].(string))
	}
	// The two 0.9 buckets tie on fused score and keep the bucket-key order.
	want := []string{"high", "tie-a", "tie-b", "low"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

// datedRerankRows builds rows on the given days, in the given order, so a page
// composition can be asserted by day.
func datedRerankRows(days ...string) []*memoryFusionScore {
	rows := make([]*memoryFusionScore, 0, len(days))
	for index, day := range days {
		rows = append(rows, &memoryFusionScore{
			Row: map[string]interface{}{
				"id":       memoryStringParam(int64(index + 1)),
				"content":  "row " + memoryStringParam(int64(index+1)),
				"valid_at": day + " 00:00:00",
			},
			Score: 1 / float64(index+1),
		})
	}
	return rows
}

// TestBalanceMemoryPageByDateCapsTheDominantSession pins the page composition
// rule: relevance alone put 46 of 60 rows on the last session, and a question
// that asks for an order then has nothing to order.
func TestBalanceMemoryPageByDateCapsTheDominantSession(t *testing.T) {
	days := make([]string, 0, 90)
	for i := 0; i < 60; i++ {
		days = append(days, "2024-04-25")
	}
	for i := 0; i < 20; i++ {
		days = append(days, "2024-04-05")
	}
	for i := 0; i < 10; i++ {
		days = append(days, "2024-03-15")
	}

	balanced := balanceMemoryPageByDate(datedRerankRows(days...), 60)
	if len(balanced) != len(days) {
		t.Fatalf("balancing dropped rows: %d of %d", len(balanced), len(days))
	}
	// The cap is a third of the page (60/3), so the balanced head is 20 + 20 + 10
	// rows; the dominant session's surplus follows it. Only 30 rows of this pool
	// come from the other sessions, so a 60-row page cannot hold fewer than 30
	// dominant rows — what the cap guarantees is that the other sessions are all
	// on the page before any surplus row is.
	const head = 20 + 20 + 10
	counts := map[string]int{}
	for index, row := range balanced {
		day := memoryRowDateKey(row.Row)
		if index >= head {
			if day != "2024-04-25" {
				t.Fatalf("surplus row %d is %s, want only the dominant session", index, day)
			}
			continue
		}
		counts[day]++
	}
	if counts["2024-04-25"] != 20 {
		t.Fatalf("dominant session kept %d rows in the balanced head, want 20", counts["2024-04-25"])
	}
	for day, count := range counts {
		if count < 8 {
			t.Fatalf("%s kept only %d rows on the page", day, count)
		}
	}
}

// TestBalanceMemoryPageByDateCapsAPoolTheSizeOfThePage pins the case that used
// to be skipped. The cap is a share of the page, so a pool of exactly one page
// still has to give the older sessions their rows; returning early left every
// memory without a reranker unbalanced.
func TestBalanceMemoryPageByDateCapsAPoolTheSizeOfThePage(t *testing.T) {
	days := make([]string, 0, 60)
	for i := 0; i < 40; i++ {
		days = append(days, "2024-04-25")
	}
	for i := 0; i < 20; i++ {
		days = append(days, "2024-04-05")
	}
	rows := datedRerankRows(days...)

	balanced := balanceMemoryPageByDate(rows, 60)
	if len(balanced) != len(rows) {
		t.Fatalf("balancing dropped rows: %d of %d", len(balanced), len(rows))
	}
	// The cap is 60/2 = 30 per date, so the 30th row onward is the other date
	// before the dominant session's surplus resumes.
	const capPerDate = 30
	if day := memoryRowDateKey(balanced[capPerDate].Row); day != "2024-04-05" {
		t.Fatalf("row %d is %s, want the other session", capPerDate, day)
	}
	// The balanced head is 30 + 20 rows; the dominant session's remaining 10
	// rows follow it, so the head must hold exactly the cap and nothing more.
	head := 0
	for index := 0; index < capPerDate+20; index++ {
		if day := memoryRowDateKey(balanced[index].Row); day == "2024-04-25" {
			head++
		}
	}
	if head != capPerDate {
		t.Fatalf("dominant session kept %d rows in the head, want %d", head, capPerDate)
	}
	if day := memoryRowDateKey(balanced[capPerDate+20].Row); day != "2024-04-25" {
		t.Fatalf("surplus row is %s, want the dominant session's remainder", day)
	}
}

// TestBalanceMemoryPageByDateLeavesAShallowPoolAlone pins the no-op cases: a pool
// no deeper than the page has nothing to rebalance, and a single session is not
// a crowd.
func TestBalanceMemoryPageByDateLeavesAShallowPoolAlone(t *testing.T) {
	shallow := datedRerankRows("2024-04-25", "2024-04-05", "2024-03-15")
	if got := balanceMemoryPageByDate(shallow, 3); len(got) != 3 || got[0] != shallow[0] {
		t.Fatalf("a pool the size of the page was reordered: %#v", got)
	}

	single := make([]string, 0, 30)
	for i := 0; i < 30; i++ {
		single = append(single, "2024-04-25")
	}
	rows := datedRerankRows(single...)
	if got := balanceMemoryPageByDate(rows, 10); len(got) != 30 || got[0] != rows[0] {
		t.Fatalf("a single-session pool was reordered: %d rows", len(got))
	}
}

// TestBalanceMemoryPageByDateKeepsUndatedRowsLast pins that a row without a day
// never counts as a session and is never promoted by the cap.
func TestBalanceMemoryPageByDateKeepsUndatedRowsLast(t *testing.T) {
	days := make([]string, 0, 45)
	for i := 0; i < 40; i++ {
		days = append(days, "2024-04-25")
	}
	for i := 0; i < 5; i++ {
		days = append(days, "2024-03-15")
	}
	rows := datedRerankRows(days...)
	undated := &memoryFusionScore{Row: map[string]interface{}{"id": "x", "content": "no date"}, Score: 0.5}
	rows = append(rows[:10], append([]*memoryFusionScore{undated}, rows[10:]...)...)

	balanced := balanceMemoryPageByDate(rows, 30)
	for index, row := range balanced {
		if row == undated && index < 8 {
			t.Fatalf("undated row promoted to position %d", index)
		}
	}
	if len(balanced) != len(rows) {
		t.Fatalf("balancing dropped rows: %d of %d", len(balanced), len(rows))
	}
}

// TestBalanceMemoryPageByDatePreservesHighRankedMinorityEventDates pins that rare
// event dates already inside the top-limit page are not exiled past the page
// boundary by the 90% session-coverage split, while far-tail incidental dates
// remain unpromoted.
func TestBalanceMemoryPageByDatePreservesHighRankedMinorityEventDates(t *testing.T) {
	days := make([]string, 0, 100)
	for i := 0; i < 4; i++ {
		days = append(days, "2024-03-15")
	}
	days = append(days, "2024-03-12", "2024-03-10") // ranks 5 and 6 (minority event dates)
	for i := 0; i < 30; i++ {
		days = append(days, "2024-03-15")
	}
	for i := 0; i < 30; i++ {
		days = append(days, "2024-03-28")
	}
	for i := 0; i < 30; i++ {
		days = append(days, "2024-04-10")
	}
	days = append(days, "2021-01-01") // far-tail incidental date past limit=60

	rows := datedRerankRows(days...)
	march12 := rows[4]
	march10 := rows[5]
	strayTail := rows[len(rows)-1]

	balanced := balanceMemoryPageByDate(rows, 60)
	if len(balanced) != len(rows) {
		t.Fatalf("balancing dropped rows: %d of %d", len(balanced), len(rows))
	}
	page := balanced[:60]
	found12, found10, foundTail := false, false, false
	for _, r := range page {
		if r == march12 {
			found12 = true
		}
		if r == march10 {
			found10 = true
		}
		if r == strayTail {
			foundTail = true
		}
	}
	if !found12 || !found10 {
		t.Fatalf("minority event dates inside limit were dropped from top 60: march12=%v march10=%v", found12, found10)
	}
	if foundTail {
		t.Fatalf("far-tail incidental date past limit should not be promoted into top 60")
	}
}

// TestMemoryRerankEnabledReadsBothModels pins what turns the deeper fusion pool
// on: either configured model, and nothing else.
func TestMemoryRerankEnabledReadsBothModels(t *testing.T) {
	decision := "decision-row-id"
	rerank := "bge-reranker-v2-m3@NVIDIA@rerank"
	if memoryRerankEnabled(nil) {
		t.Fatal("a nil memory cannot rerank")
	}
	if memoryRerankEnabled(&entity.Memory{}) {
		t.Fatal("an unconfigured memory must not pay for a deeper pool")
	}
	if !memoryRerankEnabled(&entity.Memory{TenantDecisionID: &decision}) {
		t.Fatal("the decision model must enable reranking")
	}
	if !memoryRerankEnabled(&entity.Memory{RerankID: &rerank}) {
		t.Fatal("the reranking model must enable reranking")
	}
}

// conflictTestRows builds rows with a message id, so the pairing can tag both
// sides of a contradiction by the id the answer cites.
func conflictTestRows(contents ...string) []*memoryFusionScore {
	rows := make([]*memoryFusionScore, 0, len(contents))
	for index, content := range contents {
		rows = append(rows, &memoryFusionScore{
			Row: map[string]interface{}{
				"message_id": memoryStringParam(int64(index + 1)),
				"content":    content,
			},
		})
	}
	return rows
}

// TestPairMemoryConflictsMovesTheDenialNextToItsClaim pins the mechanism the
// prompt cannot do on its own: relevance ranks a denial far from the claim it
// contradicts, so the pair is moved together and tagged with each other's id.
func TestPairMemoryConflictsMovesTheDenialNextToItsClaim(t *testing.T) {
	rows := conflictTestRows(
		"The application uses Flask and exposes POST /login endpoints.",
		"The project gallery uses Bootstrap 5.3.0 cards.",
		"The deployment runs nightly against the staging host.",
		"The user has never implemented Bootstrap components in the portfolio site.",
	)
	paired := pairMemoryConflicts(rows, len(rows))

	want := []string{
		"The application uses Flask and exposes POST /login endpoints.",
		"The project gallery uses Bootstrap 5.3.0 cards.",
		"The user has never implemented Bootstrap components in the portfolio site.",
		"The deployment runs nightly against the staging host.",
	}
	if len(paired) != len(want) {
		t.Fatalf("kept %d rows, want %d", len(paired), len(want))
	}
	for index, content := range want {
		if paired[index].Row["content"] != content {
			t.Fatalf("row %d = %v, want %v", index, paired[index].Row["content"], content)
		}
	}
	if paired[1].Row["conflict_of"] != memoryRowID(rows[3].Row) {
		t.Fatalf("claim tagged with %v, want the denial's id", paired[1].Row["conflict_of"])
	}
	if paired[2].Row["conflict_of"] != memoryRowID(rows[1].Row) {
		t.Fatalf("denial tagged with %v, want the claim's id", paired[2].Row["conflict_of"])
	}
}

// TestPairMemoryConflictsLeavesUnrelatedDenialsAlone keeps a denial from being
// dragged next to a claim that merely shares the conversation's vocabulary.
func TestPairMemoryConflictsLeavesUnrelatedDenialsAlone(t *testing.T) {
	rows := conflictTestRows(
		"The autocomplete widget caches geocoding results.",
		"The billing page lists past invoices.",
		"The service has never exposed an admin endpoint.",
		"The cache warms on the first request of the day.",
	)
	paired := pairMemoryConflicts(rows, len(rows))

	for index := range rows {
		if paired[index] != rows[index] {
			t.Fatalf("row %d moved, want the relevance order kept", index)
		}
	}
	if _, tagged := rows[2].Row["conflict_of"]; tagged {
		t.Fatal("an unrelated denial was tagged")
	}
}

// TestPairMemoryConflictsReadsChineseDenials covers the other script: a denial
// spelled without spaces still pairs with the row it argues with.
func TestPairMemoryConflictsReadsChineseDenials(t *testing.T) {
	initMemoryConflictTestTokenizer(t)
	rows := conflictTestRows(
		"Kubernetes 集群的配置文件放在 config 目录。",
		"账单导出脚本每周运行一次。",
		"证书轮换任务由运维负责。",
		"用户从未配置过 Kubernetes 集群。",
	)
	paired := pairMemoryConflicts(rows, len(rows))

	if paired[1].Row["content"] != "用户从未配置过 Kubernetes 集群。" {
		t.Fatalf("denial not placed after its claim: %v", paired[1].Row["content"])
	}
	if paired[1].Row["conflict_of"] != memoryRowID(rows[0].Row) {
		t.Fatalf("denial tagged with %v, want the claim's id", paired[1].Row["conflict_of"])
	}
}

// TestPairMemoryConflictsOnlyTouchesThePage keeps rows past the page boundary
// where they are: an offset walk must not be reordered by a pairing it cannot
// see.
func TestPairMemoryConflictsOnlyTouchesThePage(t *testing.T) {
	rows := conflictTestRows(
		"The project gallery uses Bootstrap 5.3.0 cards.",
		"The deployment runs nightly.",
		"The billing page lists invoices.",
		"The user has never implemented Bootstrap components.",
	)
	paired := pairMemoryConflicts(rows, 3)

	for index := range rows {
		if paired[index] != rows[index] {
			t.Fatalf("row %d moved, want the page-bounded order", index)
		}
	}
}

// TestOrderMemoryRerankKeepsTheFusedOrderOnASameDayTie covers day-granular
// dates: two statements from one session share a date, and the reranker is not
// the place that decides which is current — applyMemoryRowBoosts is.
func TestOrderMemoryRerankKeepsTheFusedOrderOnASameDayTie(t *testing.T) {
	rows := []*memoryFusionScore{
		{Row: map[string]interface{}{
			"message_id": memoryStringParam(int64(31598)),
			"content":    "10 classification problems completed",
			"valid_at":   "2024-04-25 00:00:00",
		}},
		{Row: map[string]interface{}{
			"message_id": memoryStringParam(int64(31664)),
			"content":    "15 classification problems completed",
			"valid_at":   "2024-04-25 00:00:00",
		}},
	}
	ordered := orderMemoryRerank(rows, []float64{0.80, 0.79}, []bool{true, true})

	if ordered[0].Row["content"] != "10 classification problems completed" {
		t.Fatalf("same-day tie reordered the page: %v", ordered[0].Row["content"])
	}
}

// TestApplyMemoryRowBoostsPrefersTheNewerRow pins the recency multiplier: two
// rows the arms ranked equally are separated by how recent they are, and the
// boost is small enough that a clear score gap still wins.
func TestApplyMemoryRowBoostsPrefersTheNewerRow(t *testing.T) {
	for _, tc := range []struct{ queryDate, asOf string }{
		{"2024-04-25 00:00:00", ""},
		{"2024-04-25", ""},
		// query_date takes precedence even when both rows are old relative to as_of.
		{"2024-04-25T08:00:00+08:00", "2026-04-25 00:00:00"},
		{"", "2024-04-25T00:00:00Z"},
	} {
		rows := []*memoryFusionScore{
			{Row: map[string]interface{}{"content": "older", "valid_at": "2023-06-01 00:00:00"}, Score: 0.020},
			{Row: map[string]interface{}{"content": "newer", "valid_at": "2024-04-01 00:00:00"}, Score: 0.020},
		}
		applyMemoryRowBoosts(rows, map[string]interface{}{"query_date": tc.queryDate, "as_of": tc.asOf, "boosts": "recency"})
		if rows[0].Row["content"] != "newer" {
			t.Errorf("query_date=%q as_of=%q: got %v first, want newer", tc.queryDate, tc.asOf, rows[0].Row["content"])
		}
	}

	clear := []*memoryFusionScore{
		{Row: map[string]interface{}{"content": "older but ranked high", "valid_at": "2023-06-01 00:00:00"}, Score: 0.030},
		{Row: map[string]interface{}{"content": "newer but ranked low", "valid_at": "2024-04-01 00:00:00"}, Score: 0.010},
	}
	applyMemoryRowBoosts(clear, map[string]interface{}{"query_date": "2024-04-25 00:00:00", "boosts": "recency"})
	if clear[0].Row["content"] != "older but ranked high" {
		t.Fatalf("recency overrode a clear fusion gap: %v", clear[0].Row["content"])
	}
}

// TestApplyMemoryRowBoostsNoneKeepsFusionOrder covers the ablation switch: the
// runner has to be able to turn the multipliers off without a code change.
func TestApplyMemoryRowBoostsNoneKeepsFusionOrder(t *testing.T) {
	rows := []*memoryFusionScore{
		{Row: map[string]interface{}{"content": "older", "valid_at": "2023-06-01 00:00:00"}, Score: 0.020},
		{Row: map[string]interface{}{"content": "newer", "valid_at": "2024-04-01 00:00:00"}, Score: 0.020},
	}
	applyMemoryRowBoosts(rows, map[string]interface{}{"query_date": "2024-04-25 00:00:00", "boosts": "none"})

	if rows[0].Row["content"] != "older" {
		t.Fatalf("boosts=none reordered the rows: %v", rows[0].Row["content"])
	}
}

// TestProjectMemoryRowInlinesEarlierStates pins the update as the reader sees
// it: the current wording plus the wording it replaced, newest first.
func TestProjectMemoryRowInlinesEarlierStates(t *testing.T) {
	entry := &memoryFusionScore{Row: map[string]interface{}{
		"message_id": memoryStringParam(int64(7)),
		"content":    "templates include register, login, dashboard and transactions",
		"meta": encodeMemoryRowMeta(memoryRowMeta{
			History: []string{"templates include register, login", "templates include register, login and dashboard"},
		}),
	}}
	projected := projectMemoryRow(entry)
	content, _ := projected["content"].(string)
	want := "templates include register, login, dashboard and transactions (earlier: templates include register, login and dashboard / templates include register, login)"
	if content != want {
		t.Fatalf("content = %q, want %q", content, want)
	}
}

// TestMemoryDecisionWindowFitsOneDecisionRequest pins the window arithmetic:
// graded scoring asks one choice question per candidate, and one decision
// request accepts at most models.MaxDecisionQuestions questions.
func TestMemoryDecisionWindowFitsOneDecisionRequest(t *testing.T) {
	if memoryRerankDecisionWindow < 1 {
		t.Fatalf("decision window = %d, want at least one candidate", memoryRerankDecisionWindow)
	}
	if memoryRerankDecisionWindow > models.MaxDecisionQuestions {
		t.Fatalf("decision window = %d, over the endpoint's %d questions per request",
			memoryRerankDecisionWindow, models.MaxDecisionQuestions)
	}
	if memoryRerankDecisionWindow < 10 {
		t.Fatalf("decision window = %d, want the paper's shared window (10-20); "+
			"isolated scoring was the weakest configuration", memoryRerankDecisionWindow)
	}
	if len(memoryDecisionGradingCriteria) != memoryRerankDecisionGrades {
		t.Fatalf("grading criteria = %d levels, want %d", len(memoryDecisionGradingCriteria), memoryRerankDecisionGrades)
	}
}

// TestMemoryDecisionExpectedGrade pins the graded-scoring score: the expected
// grade sum(g * P(g)) over the 0..3 rubric, falling back to the chosen label
// when a provider returns no distribution, and unjudged when it returns neither.
func TestMemoryDecisionExpectedGrade(t *testing.T) {
	probabilities := map[string]float64{"0": 0.1, "1": 0.1, "2": 0.2, "3": 0.6}
	answer := models.DecisionAnswer{Type: "choice", Probabilities: probabilities}
	grade, ok := memoryDecisionExpectedGrade(answer)
	if !ok || math.Abs(grade-2.3) > 1e-9 {
		t.Fatalf("expected grade = (%v, %v), want (2.3, true)", grade, ok)
	}
	if grade, ok := memoryDecisionExpectedGrade(models.DecisionAnswer{Type: "choice"}); ok {
		t.Fatalf("empty answer judged as grade %v", grade)
	}
	chosen := "2"
	if grade, ok := memoryDecisionExpectedGrade(models.DecisionAnswer{Type: "choice", Choice: &chosen}); !ok || grade != 2 {
		t.Fatalf("choice-only answer = (%v, %v), want (2, true)", grade, ok)
	}
	if grade, ok := memoryDecisionExpectedGrade(models.DecisionAnswer{Type: "choice", Probabilities: map[string]float64{"7": 1}}); ok {
		t.Fatalf("out-of-rubric label judged as grade %v", grade)
	}
}

// TestGradedDecisionOrderFollowsExpectedGrade pins that the graded decision
// scores flow through the same pool-normalised ordering as the cross-encoder:
// higher expected grade first, ties keep the fused order, unjudged rows follow.
func TestGradedDecisionOrderFollowsExpectedGrade(t *testing.T) {
	rows := []*memoryFusionScore{
		{Row: map[string]interface{}{"content": "fused-first, low"}},
		{Row: map[string]interface{}{"content": "fused-second, high"}},
		{Row: map[string]interface{}{"content": "fused-third, high"}},
		{Row: map[string]interface{}{"content": "fused-fourth, unjudged"}},
	}
	grades := []float64{1.0, 2.8, 2.8, 0}
	judged := []bool{true, true, true, false}
	normaliseRerankScores(grades, judged)
	ordered := orderMemoryRerank(rows, grades, judged)
	got := []string{
		ordered[0].Row["content"].(string),
		ordered[1].Row["content"].(string),
		ordered[2].Row["content"].(string),
		ordered[3].Row["content"].(string),
	}
	want := []string{
		"fused-second, high",
		"fused-third, high",
		"fused-first, low",
		"fused-fourth, unjudged",
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

func TestOrderMemoryRerankRetainsScopedStatements(t *testing.T) {
	for _, field := range []string{"memory_id", "message_type", "valid_at", "invalid_at", "session_id"} {
		t.Run(field, func(t *testing.T) {
			rows := rerankTestRows("Uses Postgres", "USES   Postgres", "Uses Postgres")
			rows[2].Row[field] = "different"
			got := orderMemoryRerank(rows, []float64{0.4, 0.9, 0.7}, []bool{true, true, true})
			if len(got) != 2 || got[0] != rows[1] || got[1] != rows[2] {
				t.Fatalf("kept %v, want the best representative and the other scope", got)
			}
		})
	}
}

func TestMemoryRowDeniedMatchesContractionsAndChinesePhrases(t *testing.T) {
	initMemoryConflictTestTokenizer(t)
	for _, token := range []string{
		"haven't", "hasn't", "hadn't", "didn't", "doesn't", "don't", "wasn't", "isn't", "aren't",
	} {
		for _, word := range []string{token, strings.ReplaceAll(token, "'", "’")} {
			if !memoryRowDenied("I '" + word + "' use Postgres.") {
				t.Errorf("missed %q", word)
			}
		}
	}
	for _, phrase := range []string{"不再", "不是", "不会", "不能", "并非", "并不"} {
		if !memoryRowDenied("用户" + phrase + "使用 PostgreSQL。") {
			t.Errorf("missed %q", phrase)
		}
	}
	for _, text := range []string{"adont", "don'tpanic", "prefixdon’t", "not", "不便", "v1don't", "rock'n'don't", "a piano longer than two meters",
		"用户会合并不同的 PostgreSQL 分支", "项目计划合并非默认选项"} {
		if memoryRowDenied(text) {
			t.Errorf("unexpected denial in %q", text)
		}
	}
}

func TestPairMemoryConflictsSkipsGenericChineseSubject(t *testing.T) {
	initMemoryConflictTestTokenizer(t)
	for _, denial := range []string{"用户不再使用 PostgreSQL。", "They don’t use PostgreSQL."} {
		rows := conflictTestRows("用户喜欢 MySQL。", "The database in use is PostgreSQL.", denial)
		claim, contrary := rows[1], rows[2]
		paired := pairMemoryConflicts(rows, len(rows))
		if paired[0] != rows[0] || paired[1] != claim || paired[2] != contrary {
			t.Fatalf("unexpected pairing order for %q: %v", denial, paired)
		}
		if _, ok := rows[0].Row["conflict_of"]; ok {
			t.Fatalf("unrelated row matched for %q", denial)
		}
		if claim.Row["conflict_of"] != memoryRowID(contrary.Row) || contrary.Row["conflict_of"] != memoryRowID(claim.Row) {
			t.Fatalf("missing reciprocal conflict IDs for %q", denial)
		}
	}
}

func initMemoryConflictTestTokenizer(t *testing.T) {
	t.Helper()
	if tokenizer.IsInitialized() {
		return
	}
	if err := tokenizer.Init(&tokenizer.PoolConfig{MinSize: 1, MaxSize: 1}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tokenizer.Close() })
}

func TestPairMemoryConflictsSkipsGenericChineseProjectTerms(t *testing.T) {
	initMemoryConflictTestTokenizer(t)
	rows := conflictTestRows(
		"项目已上线",
		"项目使用 PostgreSQL 存储数据",
		"团队今天发布了新版",
		"项目不再使用 PostgreSQL",
	)
	claim, denial := rows[1], rows[3]
	paired := pairMemoryConflicts(rows, len(rows))
	if paired[0] != rows[0] || paired[1] != claim || paired[2] != denial || paired[3] != rows[2] {
		t.Fatalf("unrelated project row changed the pairing: %+v", paired)
	}
	if claim.Row["conflict_of"] != memoryRowID(denial.Row) || denial.Row["conflict_of"] != memoryRowID(claim.Row) {
		t.Fatal("missing reciprocal conflict IDs")
	}
}
