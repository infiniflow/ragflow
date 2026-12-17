package mcp

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"ragflow/internal/permission"
	"ragflow/internal/tokenizer"
)

func TestResolveDatasetQuestion(t *testing.T) {
	if err := tokenizer.Init(&tokenizer.PoolConfig{MinSize: 1, MaxSize: 2}); err != nil {
		t.Fatal(err)
	}
	defer tokenizer.Close()
	for _, q := range []string{"出差住宿怎么报销？", "员工出差报销标准是什么？", "请帮我查询一下出差住宿怎么报销？"} {
		var keywords []string
		c := &ServiceConnector{FindDatasets: func(_ context.Context, terms []string) ([]map[string]any, bool, error) {
			keywords = terms
			return []map[string]any{{"id": "kb", "name": "财务报销制度"}}, false, nil
		}}
		got, err := c.ResolveDatasets(t.Context(), ResolveRequest{Question: q, Limit: 5})
		if err != nil || len(keywords) > 26 || !slices.Contains(keywords, "报销") || len(got.Datasets) != 1 || got.Datasets[0].ID != "kb" {
			t.Fatalf("%s: %v %+v %v", q, keywords, got, err)
		}
	}
}

func TestResolveDatasetDescription(t *testing.T) {
	c := NewServiceConnector(func(_ context.Context, _, _ int, _, _ string) ([]map[string]any, int64, error) {
		return []map[string]any{{"id": "kb", "name": "财务制度", "description": "报销规定"}}, 1, nil
	}, nil, nil)
	for hint, want := range map[string]string{"财务制度": "", "财务": "报销规定"} {
		got, err := c.ResolveDatasets(t.Context(), ResolveRequest{NameHint: hint, Limit: 5})
		if err != nil || len(got.Datasets) != 1 || got.Datasets[0].Description != want {
			t.Fatalf("hint %q: %+v %v", hint, got, err)
		}
	}
}

func TestResolveDatasets(t *testing.T) {
	calls := 0
	unavailable := errors.New("directory unavailable")
	c := NewServiceConnector(func(ctx context.Context, _, _ int, name, keyword string) ([]map[string]any, int64, error) {
		calls++
		if name == "" && keyword == "" {
			t.Fatal("unfiltered lookup")
		}
		if name == "offline" {
			return nil, 0, unavailable
		}
		if permission.UserIDFromContext(ctx) != "alice" {
			return nil, 0, nil
		}
		return []map[string]any{
			{"id": "a", "name": "财务制度"},
			{"id": "b", "name": "财务", "description": strings.Repeat("文", 180)},
			{"id": "c", "name": "财务"},
		}, 3, nil
	}, nil, nil)
	ctx := permission.WithIdentity(t.Context(), "alice", "")
	req := ResolveRequest{NameHint: "财务", Limit: 1}
	got, err := c.ResolveDatasets(ctx, req)
	if err != nil || calls != 2 || !got.HasMore || len(got.Datasets) != 1 || got.Datasets[0].ID != "b" || utf8.RuneCountInString(got.Datasets[0].Description) != 160 {
		t.Fatalf("rank: %+v %v", got, err)
	}
	req.Limit = 5
	got, err = c.ResolveDatasets(ctx, req)
	if err != nil || len(got.Datasets) != 3 || got.HasMore {
		t.Fatalf("dedup: %+v %v", got, err)
	}
	got, err = c.ResolveDatasets(permission.WithIdentity(t.Context(), "bob", ""), req)
	if err != nil || len(got.Datasets) != 0 || got.HasMore {
		t.Fatalf("tenant: %+v %v", got, err)
	}
	for _, hint := range []string{"%_", "财_", "不存在"} {
		req.NameHint = hint
		got, err = c.ResolveDatasets(ctx, req)
		if err != nil || len(got.Datasets) != 0 || got.HasMore {
			t.Fatalf("literal %q: %+v %v", hint, got, err)
		}
	}
	req.NameHint = "offline"
	if _, err = c.ResolveDatasets(ctx, req); !errors.Is(err, unavailable) {
		t.Fatalf("error: %v", err)
	}
	req.NameHint = "  "
	if _, err = c.ResolveDatasets(ctx, req); err == nil {
		t.Fatal("empty query accepted")
	}
}

func TestResolveDatasetWildcardName(t *testing.T) {
	var calls [][2]string
	c := NewServiceConnector(func(_ context.Context, _, _ int, name, keyword string) ([]map[string]any, int64, error) {
		calls = append(calls, [2]string{name, keyword})
		if name == "%" {
			return []map[string]any{{"id": "pct", "name": "%"}}, 1, nil
		}
		return []map[string]any{{"id": "wild", "name": "RAD notes"}}, 1, nil
	}, nil, nil)
	got, err := c.ResolveDatasets(t.Context(), ResolveRequest{NameHint: "%", Limit: 5})
	if err != nil || len(got.Datasets) != 1 || got.Datasets[0].ID != "pct" {
		t.Fatalf("wildcard-name dataset: %+v %v", got, err)
	}
	if len(calls) != 2 || calls[0] != [2]string{"%", ""} || calls[1] != [2]string{"", "%"} {
		t.Fatalf("lookups = %v, want exact-name then partial lookup", calls)
	}
}

func TestResolveDatasetEvidence(t *testing.T) {
	if err := tokenizer.Init(&tokenizer.PoolConfig{MinSize: 1, MaxSize: 2}); err != nil {
		t.Fatal(err)
	}
	defer tokenizer.Close()
	c := &ServiceConnector{FindDatasets: func(ctx context.Context, terms []string) ([]map[string]any, bool, error) {
		if !slices.Contains(terms, "差旅") || !slices.Contains(terms, "酒店") {
			t.Fatalf("missing concepts %v", terms)
		}
		return []map[string]any{
			{"id": "a", "name": "制度", "description": "差旅管理"},
			{"id": "b", "name": "档案", "tags": []string{"酒店"}},
			{"id": "c", "name": "无关"},
			{"id": "d", "name": "出差指南"},
		}, false, nil
	}}
	req := ResolveRequest{Question: "出差住宿多少钱", Concepts: []string{"酒店"}, Limit: 5}
	got, err := c.ResolveDatasets(t.Context(), req)
	if err != nil || len(got.Datasets) != 3 || got.Guidance == "" || got.Datasets[0].ID != "d" || !slices.Contains(got.Datasets[1].MatchedOn, "related_description") || !slices.Contains(got.Datasets[2].MatchedOn, "related_tag") {
		t.Fatalf("%+v %v", got, err)
	}
	req.Limit = 1
	got, err = c.ResolveDatasets(t.Context(), req)
	if err != nil || len(got.Datasets) != 1 || !got.HasMore || got.Guidance == "" {
		t.Fatalf("truncated ambiguity: %+v %v", got, err)
	}
	req.Question = "？"
	req.Concepts = nil
	got, err = c.ResolveDatasets(t.Context(), req)
	if err != nil || len(got.Datasets) != 0 || got.Guidance == "" {
		t.Fatalf("empty query terms: %+v %v", got, err)
	}
}

func TestResolveDatasetUnstemmedTerms(t *testing.T) {
	if err := tokenizer.Init(&tokenizer.PoolConfig{MinSize: 1, MaxSize: 2}); err != nil {
		t.Fatal(err)
	}
	defer tokenizer.Close()
	var keywords []string
	c := &ServiceConnector{FindDatasets: func(_ context.Context, terms []string) ([]map[string]any, bool, error) {
		keywords = terms
		return []map[string]any{{"id": "kb", "name": "Company policy"}}, false, nil
	}}
	got, err := c.ResolveDatasets(t.Context(), ResolveRequest{Question: "company policy", Limit: 5})
	if err != nil || len(got.Datasets) != 1 || got.Datasets[0].ID != "kb" {
		t.Fatalf("raw dataset name not matched: %+v %v (terms %v)", got, err, keywords)
	}
	if !slices.Contains(keywords, "company") || !slices.Contains(keywords, "compani") {
		t.Fatalf("want both raw and analyzed terms, got %v", keywords)
	}
}

func TestResolveIndexedDocumentsPartialFailure(t *testing.T) {
	c := NewServiceConnector(func(context.Context, int, int, string, string) ([]map[string]any, int64, error) {
		return []map[string]any{
			{"id": "ok", "tenant_id": "owner", "name": "仓库库存"},
			{"id": "broken", "tenant_id": "owner", "name": "仓库出入"},
		}, 2, nil
	}, nil, nil)
	c.HasIndexedDocuments = func(_ context.Context, _, id string) (bool, error) {
		if id == "broken" {
			return false, errors.New("index offline")
		}
		return true, nil
	}
	out, err := c.ResolveDatasets(t.Context(), ResolveRequest{NameHint: "仓库", Limit: 5})
	if err != nil || len(out.Datasets) != 1 || out.Datasets[0].ID != "ok" || !out.HasMore {
		t.Fatalf("healthy candidate discarded with failing one: %+v %v", out, err)
	}
}

func TestResolveIndexedDocuments(t *testing.T) {
	c := NewServiceConnector(func(context.Context, int, int, string, string) ([]map[string]any, int64, error) {
		return []map[string]any{{"id": "empty", "tenant_id": "owner", "name": "仓库"}, {"id": "ready", "tenant_id": "owner", "name": "仓库库存"}}, 2, nil
	}, nil, nil)
	c.HasIndexedDocuments = func(_ context.Context, tenant, id string) (bool, error) {
		return tenant == "owner" && id == "ready", nil
	}
	req := ResolveRequest{NameHint: "仓库", Limit: 1}
	out, err := c.ResolveDatasets(t.Context(), req)
	if err != nil || len(out.Datasets) != 1 || out.Datasets[0].ID != "ready" {
		t.Fatalf("%+v %v", out, err)
	}
	offline := errors.New("offline")
	c.HasIndexedDocuments = func(context.Context, string, string) (bool, error) { return false, offline }
	if _, err = c.ResolveDatasets(t.Context(), req); !errors.Is(err, offline) {
		t.Fatalf("engine error: %v", err)
	}
}
