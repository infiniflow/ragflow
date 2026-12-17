package mcp

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"ragflow/internal/tokenizer"
	"ragflow/internal/utility"
)

type ResolveRequest struct {
	Concepts []string `json:"concepts,omitempty"`
	NameHint string   `json:"name_hint"`
	Question string   `json:"question"`
	Limit    int      `json:"limit"`
}

type DatasetCandidate struct {
	MatchedTerms []string `json:"matched_terms,omitempty"`
	MatchedOn    []string `json:"matched_on,omitempty"`
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Description  string   `json:"description,omitempty"`
}

type ResolveOutput struct {
	Guidance string             `json:"guidance,omitempty"`
	Datasets []DatasetCandidate `json:"datasets"`
	HasMore  bool               `json:"has_more"`
}

// ResolveDatasets treats explicit names as scope constraints. A question
// without a name can also match descriptions and authorized tag vocabularies.
func (c *ServiceConnector) ResolveDatasets(ctx context.Context, req ResolveRequest) (*ResolveOutput, error) {
	hint := strings.TrimSpace(req.NameHint)
	question := strings.TrimSpace(req.Question)
	if hint == "" && question == "" {
		return nil, errors.New("请至少填写一项：name_hint（例如李清照）或 question（例如李清照有哪些代表作？）")
	}
	if req.Limit < 1 || req.Limit > 20 {
		return nil, errors.New("limit 必须在 1 至 20 之间")
	}
	if len(req.Concepts) > 0 && question == "" {
		return nil, errors.New("请在 question 中填写原问题，再补充 concepts")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	terms, err := datasetTerms(question)
	if err != nil {
		return nil, err
	}
	expanded := relatedTerms(question, terms, req.Concepts)
	out := &ResolveOutput{Datasets: []DatasetCandidate{}}
	var rows []map[string]any
	if hint != "" {
		// Run the exact-name lookup for every nonblank hint, including names
		// made only of LIKE wildcard characters such as "%" or "_". Wildcard
		// escaping applies to the partial lookup inside the listing service.
		for _, pair := range [][2]string{{hint, ""}, {"", hint}} {
			page, total, err := c.listDatasets(ctx, 1, 20, pair[0], pair[1])
			if err != nil {
				return nil, err
			}
			out.HasMore = out.HasMore || total > int64(len(page))
			rows = append(rows, page...)
		}
	} else if len(terms)+len(expanded) > 0 {
		if c.FindDatasets == nil {
			return nil, errors.New("dataset discovery unavailable")
		}
		rows, out.HasMore, err = c.FindDatasets(ctx, slices.Concat(terms, expanded))
		if err != nil {
			return nil, err
		}
	}
	tenants := make(map[string]string)
	scores := make(map[string]int)
	for _, row := range rows {
		id, _ := row["id"].(string)
		title, _ := row["name"].(string)
		desc, _ := row["description"].(string)
		documents, _ := row["documents"].([]string)
		tags, _ := row["tags"].([]string)
		name := strings.ToLower(title)
		if _, seen := scores[id]; id == "" || seen || !strings.Contains(name, strings.ToLower(hint)) {
			continue
		}
		candidate := DatasetCandidate{ID: id, Name: title, Description: utility.TruncateRunes(desc, 160)}
		score := 0
		if hint != "" {
			score = 1
			if strings.EqualFold(title, hint) {
				score = 1000
			}
		}
		description := strings.ToLower(desc)
		for i, group := range [][]string{terms, expanded} {
			for _, term := range group {
				field, weight := "", 0
				switch {
				case strings.Contains(name, term):
					field, weight = "name", 6
				case strings.Contains(description, term):
					field, weight = "description", 4
				case slices.Contains(documents, term):
					field, weight = "document", 3
				case slices.Contains(tags, term):
					field, weight = "tag", 2
				default:
					continue
				}
				if i == 1 {
					field = "related_" + field
					weight /= 2
				}
				score += weight
				if len(candidate.MatchedTerms) < 4 {
					candidate.MatchedTerms = append(candidate.MatchedTerms, term)
				}
				if !slices.Contains(candidate.MatchedOn, field) {
					candidate.MatchedOn = append(candidate.MatchedOn, field)
				}
			}
		}
		if score == 0 {
			continue
		}
		tenants[id], _ = row["tenant_id"].(string)
		scores[id] = score
		out.Datasets = append(out.Datasets, candidate)
	}
	slices.SortFunc(out.Datasets, func(a, b DatasetCandidate) int {
		return cmp.Or(cmp.Compare(scores[b.ID], scores[a.ID]), cmp.Compare(a.ID, b.ID))
	})
	// Bound index probes even when the directory contains many stale rows.
	// A failing probe skips only that candidate; an index problem must not
	// discard candidates already verified in the same lookup.
	available := out.Datasets[:0]
	var verifyErr error
	for i, candidate := range out.Datasets {
		if len(available) == req.Limit || i == 20 {
			out.HasMore = true
			break
		}
		if c.HasIndexedDocuments != nil {
			ok, err := c.HasIndexedDocuments(ctx, tenants[candidate.ID], candidate.ID)
			if err != nil {
				verifyErr = err
				continue
			}
			if !ok {
				continue
			}
		}
		available = append(available, candidate)
	}
	out.Datasets = available
	if verifyErr != nil {
		if len(available) == 0 {
			return nil, verifyErr
		}
		out.HasMore = true
	}
	switch {
	case out.HasMore && len(out.Datasets) == 0:
		out.Guidance = "本轮未找到候选，扫描达到上限，请补充具体库名。"
	case out.HasMore || len(out.Datasets) > 1:
		out.Guidance = "请判断各库是否相关。跨库问题可传多个 ID，无法区分时先追问，不默认选第一项。"
	case len(out.Datasets) == 0:
		out.Guidance = "未找到候选，请确认库名或换用相关概念，不自动全库检索。"
	case strings.EqualFold(out.Datasets[0].Name, hint) && hint != "":
		out.Datasets[0].Description = ""
	case hint == "" && !slices.Contains(out.Datasets[0].MatchedOn, "name"):
		out.Guidance = "仅有间接匹配，请核对候选是否相关，不确定时追问。"
	}
	return out, nil
}

// Related terms add lower-weight domain concepts. Agents can supply their own
// terminology for business domains outside the built-in vocabulary.
func relatedTerms(question string, direct, concepts []string) []string {
	question = strings.ToLower(question)
	var result []string
	add := func(term string) {
		term = strings.ToLower(strings.TrimSpace(term))
		if len(result) < 16 && utf8.RuneCountInString(term) >= 2 && utf8.RuneCountInString(term) <= 48 && strings.ContainsFunc(term, unicode.IsLetter) && !slices.Contains(direct, term) && !slices.Contains(result, term) {
			result = append(result, term)
		}
	}
	for _, term := range concepts {
		add(term)
	}
	for _, group := range [][]string{
		{"出差", "差旅", "报销", "travel expenses"},
		{"请假", "休假", "年假", "考勤", "leave policy"},
		{"工资", "薪资", "薪酬", "payroll"},
		{"缺货", "缺料", "库存不足", "物料短缺", "stockout"},
		{"替代料", "替代物料", "物料替换", "料件替代", "缺料处理"},
		{"采购", "请购", "采购订单", "procurement"},
		{"发票", "开票", "invoice"},
		{"报销", "费用核销", "reimbursement"},
	} {
		for _, term := range group {
			if strings.Contains(question, term) {
				for _, alias := range group {
					add(alias)
				}
				break
			}
		}
	}
	return result
}

// datasetTerms returns the question's analyzer tokens together with its
// unstemmed words. Elasticsearch/OpenSearch index stemmed tokens in
// content_ltks and title_tks; Infinity stores the raw text in those same
// fields, and dataset names, descriptions, document titles and tags are raw
// everywhere. Carrying both forms keeps discovery and evidence matching
// consistent across backends without stemming the metadata.
func datasetTerms(question string) ([]string, error) {
	if question == "" {
		return nil, nil
	}
	tokens, err := tokenizer.Analyze(question)
	if err != nil {
		return nil, err
	}
	var terms []string
	// Leave room for unstemmed words even on long questions: the analyzer
	// pass stops at eight tokens and the raw pass fills up to ten terms.
	add := func(text string, cap int) bool {
		term := strings.ToLower(strings.TrimSpace(text))
		switch term {
		case "制度", "标准", "规定", "公司", "员工", "请问", "帮我", "请帮", "请帮我", "一下", "查询", "查找", "帮忙", "请教", "please", "find", "show", "me",
			"多少", "有哪些", "介绍", "怎么办", "相关", "问题", "怎么做", "如何", "怎么", "什么", "哪些", "怎样", "是否", "可以", "需要", "the", "how", "what", "where", "can", "and", "for", "are", "with", "does", "from", "to", "is", "do", "my", "of", "in", "on":
			return false
		}
		if len(terms) >= cap || utf8.RuneCountInString(term) < 2 || !strings.ContainsFunc(term, unicode.IsLetter) || slices.Contains(terms, term) {
			return len(terms) >= cap
		}
		terms = append(terms, term)
		return len(terms) >= cap
	}
	for _, tok := range tokens {
		if add(tok.Text, 8) {
			break
		}
	}
	// Analyze stems English words (company -> compani). Raw words recover the
	// unstemmed forms; CJK questions stay a single raw word here, with their
	// segmented vocabulary already covered by the analyzer tokens above.
	for _, word := range strings.FieldsFunc(question, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if add(word, 10) {
			break
		}
	}
	return terms, nil
}
