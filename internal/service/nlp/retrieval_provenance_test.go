package nlp

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"ragflow/internal/permission"
)

// provenanceTestUser is the authenticated caller these cases run as; the filter
// is a no-op without one, which is itself one of the cases below.
const provenanceTestUser = "user-1"

func withProvenanceUser(ctx context.Context) context.Context {
	return permission.WithIdentity(ctx, provenanceTestUser, "tenant-1")
}

// stubReadableProvenance replaces the database lookup and records what the
// filter asked for, so a case can assert the query was batched and deduped.
func stubReadableProvenance(t *testing.T, readable func(candidates []string) []string) *[]string {
	t.Helper()
	var asked []string
	previous := readableProvenanceIDs
	readableProvenanceIDs = func(_ context.Context, datasetIDs, candidateIDs []string) ([]string, error) {
		asked = append(asked, candidateIDs...)
		return readable(candidateIDs), nil
	}
	t.Cleanup(func() { readableProvenanceIDs = previous })
	return &asked
}

func TestFilterUnreadableProvenanceDropsWhatTheCallerCannotRead(t *testing.T) {
	asked := stubReadableProvenance(t, func(candidates []string) []string {
		var readable []string
		for _, id := range candidates {
			if id != "doc-secret" {
				readable = append(readable, id)
			}
		}
		return readable
	})

	chunks := []map[string]interface{}{
		{"chunk_id": "c1", "source_doc_ids": []string{"doc-a", "doc-secret"}},
		{"chunk_id": "c2", "source_doc_ids": []interface{}{"doc-b"}},
		{"chunk_id": "c3", "source_doc_ids": "doc-c,doc-secret"},
		{"chunk_id": "c4", "content_with_weight": "no provenance here"},
	}
	req := &RetrievalRequest{KbIDs: []string{"kb-1"}}

	if err := filterUnreadableProvenance(withProvenanceUser(t.Context()), req, chunks); err != nil {
		t.Fatalf("filter returned %v", err)
	}

	if got, want := chunks[0]["source_doc_ids"], []string{"doc-a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("chunk 1 provenance = %#v, want %#v", got, want)
	}
	if got, want := chunks[1]["source_doc_ids"], []string{"doc-b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("chunk 2 provenance = %#v, want %#v", got, want)
	}
	if got, want := chunks[2]["source_doc_ids"], []string{"doc-c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("chunk 3 provenance = %#v, want %#v", got, want)
	}
	if _, exists := chunks[3]["source_doc_ids"]; exists {
		t.Fatal("a chunk without provenance grew the key")
	}
	// One lookup for the page, not one per chunk, and the repeated secret is
	// asked about once.
	want := []string{"doc-a", "doc-secret", "doc-b", "doc-c"}
	if !reflect.DeepEqual(*asked, want) {
		t.Fatalf("lookup asked for %#v, want %#v", *asked, want)
	}
}

func TestFilterUnreadableProvenanceKeepsAnEmptyListNotAMissingKey(t *testing.T) {
	stubReadableProvenance(t, func([]string) []string { return nil })

	chunks := []map[string]interface{}{
		{"chunk_id": "c1", "source_doc_ids": []string{"doc-secret"}},
	}
	if err := filterUnreadableProvenance(withProvenanceUser(t.Context()), &RetrievalRequest{KbIDs: []string{"kb-1"}}, chunks); err != nil {
		t.Fatalf("filter returned %v", err)
	}
	value, exists := chunks[0]["source_doc_ids"]
	if !exists {
		t.Fatal("the key disappeared: an artifact with sources the caller cannot see is not the same as one without provenance")
	}
	if got, want := value, []string{}; !reflect.DeepEqual(got, want) {
		t.Fatalf("provenance = %#v, want an empty list", got)
	}
}

func TestFilterUnreadableProvenanceSkipsAnonymousAndUnscopedPaths(t *testing.T) {
	previous := readableProvenanceIDs
	readableProvenanceIDs = func(context.Context, []string, []string) ([]string, error) {
		t.Fatal("the filter must not query when it has no reason to")
		return nil, nil
	}
	t.Cleanup(func() { readableProvenanceIDs = previous })

	chunks := func() []map[string]interface{} {
		return []map[string]interface{}{{"chunk_id": "c1", "source_doc_ids": []string{"doc-a"}}}
	}
	anonymous := &RetrievalRequest{KbIDs: []string{"kb-1"}}
	if err := filterUnreadableProvenance(t.Context(), anonymous, chunks()); err != nil {
		t.Fatalf("anonymous path: %v", err)
	}
	// A caller that searched by document IDs alone: the document filter above
	// leaves it alone, so this one must not empty its provenance either.
	unscoped := &RetrievalRequest{}
	if err := filterUnreadableProvenance(withProvenanceUser(t.Context()), unscoped, chunks()); err != nil {
		t.Fatalf("unscoped path: %v", err)
	}
}

// TestFilterUnreadableProvenanceRunsForCheckedDocumentScope pins the gate every
// dataset-product path reaches: it resolves the caller's readable document IDs,
// appends dataset IDs to DocIDs and sets DocumentPermissionsChecked, so a filter
// that honoured the flag would never run where products are returned.
func TestFilterUnreadableProvenanceRunsForCheckedDocumentScope(t *testing.T) {
	stubReadableProvenance(t, func(candidates []string) []string {
		var readable []string
		for _, id := range candidates {
			if id != "doc-secret" {
				readable = append(readable, id)
			}
		}
		return readable
	})

	chunks := []map[string]interface{}{
		{"chunk_id": "product", "source_doc_ids": []string{"doc-a", "doc-secret"}},
		{"chunk_id": "page", "content_with_weight": "an ordinary chunk carries no provenance"},
	}
	req := &RetrievalRequest{KbIDs: []string{"kb-1"}, DocIDs: []string{"doc-a", "kb-1"}, DocumentPermissionsChecked: true}
	if err := filterUnreadableProvenance(withProvenanceUser(t.Context()), req, chunks); err != nil {
		t.Fatalf("filter returned %v", err)
	}

	if got, want := chunks[0]["source_doc_ids"], []string{"doc-a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("product provenance = %#v, want %#v", got, want)
	}
}

func TestFilterUnreadableProvenanceFailsClosed(t *testing.T) {
	previous := readableProvenanceIDs
	readableProvenanceIDs = func(context.Context, []string, []string) ([]string, error) {
		return nil, errors.New("permission store unavailable")
	}
	t.Cleanup(func() { readableProvenanceIDs = previous })

	chunks := []map[string]interface{}{{"chunk_id": "c1", "source_doc_ids": []string{"doc-a"}}}
	err := filterUnreadableProvenance(withProvenanceUser(t.Context()), &RetrievalRequest{KbIDs: []string{"kb-1"}}, chunks)
	if err == nil {
		t.Fatal("an unanswered permission check must not be reported as a filtered page")
	}
	// The unfiltered page is still in memory; the caller must not use it.
	if got, want := chunks[0]["source_doc_ids"], []string{"doc-a"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("chunks were edited before the check answered: %#v", got)
	}
}

func TestProvenanceIDsReadsEveryShapeTheEngineReturns(t *testing.T) {
	cases := []struct {
		name  string
		value interface{}
		want  []string
		ok    bool
	}{
		{"string slice", []string{"a", "b"}, []string{"a", "b"}, true},
		{"any slice", []interface{}{"a", 7, "b"}, []string{"a", "b"}, true},
		{"csv", "a,b , c", []string{"a", "b", "c"}, true},
		{"empty string", "", nil, true},
		{"number", 42, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := provenanceIDs(c.value)
			if ok != c.ok {
				t.Fatalf("ok = %v, want %v", ok, c.ok)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ids = %#v, want %#v", got, c.want)
			}
		})
	}
}

// TestRetrievalFiltersProvenanceOnThePage reads the source instead of the
// database: the filter above is only worth anything if Retrieval actually calls
// it, and that call sits in a function this package cannot exercise without an
// engine. The guard fails if the call is dropped or moved before the page is
// built.
func TestRetrievalFiltersProvenanceOnThePage(t *testing.T) {
	source, err := os.ReadFile("retrieval.go")
	if err != nil {
		t.Fatalf("read retrieval.go: %v", err)
	}
	body := string(source)
	const call = "if err := filterUnreadableProvenance(ctx, req, filteredChunks); err != nil {"
	if got := strings.Count(body, call); got != 1 {
		t.Fatalf("Retrieval calls the provenance filter %d times, want exactly 1", got)
	}
	pageBuilt := strings.Index(body, "filteredChunks = append(filteredChunks, resultChunk)")
	guarded := strings.Index(body, call)
	if pageBuilt < 0 || guarded < 0 || guarded < pageBuilt {
		t.Fatalf("the provenance filter must run after the page is built (page %d, filter %d)", pageBuilt, guarded)
	}
}
