package engine

import (
	"context"
	"testing"

	"ragflow/internal/engine/types"

	"gorm.io/gorm"
)

type stubDocEngine struct {
	name    string
	created []string
}

func (s *stubDocEngine) CreateChunkStore(_ context.Context, _, datasetID string, _ int, _, _ string) error {
	s.created = append(s.created, datasetID)
	return nil
}
func (s *stubDocEngine) InsertChunks(context.Context, []map[string]interface{}, string, string, string) ([]string, error) {
	return nil, nil
}
func (s *stubDocEngine) UpdateChunks(context.Context, map[string]interface{}, map[string]interface{}, string, string) error {
	return nil
}
func (s *stubDocEngine) DeleteChunks(context.Context, map[string]interface{}, string, string) (int64, error) {
	return 0, nil
}
func (s *stubDocEngine) Search(context.Context, *types.SearchRequest) (*types.SearchResult, error) {
	return &types.SearchResult{Chunks: []map[string]interface{}{{"engine": s.name, "_score": 1.0}}, Total: 1}, nil
}
func (s *stubDocEngine) GetChunk(context.Context, string, string, []string) (interface{}, error) {
	return nil, nil
}
func (s *stubDocEngine) DropChunkStore(context.Context, string, string) error { return nil }
func (s *stubDocEngine) ChunkStoreExists(context.Context, string, string) (bool, error) {
	return false, nil
}
func (s *stubDocEngine) CreateMetadataStore(context.Context, string) error { return nil }
func (s *stubDocEngine) InsertMetadata(context.Context, []map[string]interface{}, string) ([]string, error) {
	return nil, nil
}
func (s *stubDocEngine) UpdateMetadata(context.Context, string, string, map[string]interface{}, string) error {
	return nil
}
func (s *stubDocEngine) DeleteMetadata(context.Context, map[string]interface{}, string) (int64, error) {
	return 0, nil
}
func (s *stubDocEngine) DeleteMetadataKeys(context.Context, string, string, []string, string) error {
	return nil
}
func (s *stubDocEngine) DropMetadataStore(context.Context, string) error { return nil }
func (s *stubDocEngine) MetadataStoreExists(context.Context, string) (bool, error) {
	return false, nil
}
func (s *stubDocEngine) SearchMetadata(context.Context, *types.SearchMetadataRequest) (*types.SearchMetadataResult, error) {
	return &types.SearchMetadataResult{}, nil
}
func (s *stubDocEngine) IndexDocument(context.Context, string, string, interface{}) error { return nil }
func (s *stubDocEngine) DeleteDocument(context.Context, string, string) error             { return nil }
func (s *stubDocEngine) BulkIndex(context.Context, string, []interface{}) (interface{}, error) {
	return nil, nil
}
func (s *stubDocEngine) GetFields([]map[string]interface{}, []string) map[string]map[string]interface{} {
	return nil
}
func (s *stubDocEngine) GetAggregation([]map[string]interface{}, string) []map[string]interface{} {
	return nil
}
func (s *stubDocEngine) GetHighlight([]map[string]interface{}, []string, string) map[string]string {
	return nil
}
func (s *stubDocEngine) RunSQL(context.Context, string, string) ([]map[string]interface{}, error) {
	return nil, nil
}
func (s *stubDocEngine) GetChunkIDs([]map[string]interface{}) []string { return nil }
func (s *stubDocEngine) KNNScores(context.Context, []map[string]interface{}, []float64, int) (map[string]interface{}, error) {
	return nil, nil
}
func (s *stubDocEngine) GetScores(map[string]interface{}) map[string]float64 { return nil }
func (s *stubDocEngine) Ping(context.Context) error                          { return nil }
func (s *stubDocEngine) Close() error                                        { return nil }
func (s *stubDocEngine) GetType() string                                     { return s.name }
func (s *stubDocEngine) SupportsPageRank() bool                              { return false }
func (s *stubDocEngine) FilterDocIdsByMetaPushdown(context.Context, *gorm.DB, []string, []map[string]interface{}, string) []string {
	return nil
}

func TestRoutingEngineUsesDatasetGroup(t *testing.T) {
	primary := &stubDocEngine{name: "primary"}
	grouped := &stubDocEngine{name: "ictihat"}
	routing := NewRoutingEngine(primary, map[string]DocEngine{"ictihat": grouped}, func(_ context.Context, datasetID string) (string, error) {
		if datasetID == "kb-ictihat" {
			return "ictihat", nil
		}
		return "", nil
	})

	if err := routing.CreateChunkStore(context.Background(), "ragflow_t", "kb-user", 8, "naive", "English"); err != nil {
		t.Fatal(err)
	}
	if err := routing.CreateChunkStore(context.Background(), "ragflow_t", "kb-ictihat", 8, "naive", "English"); err != nil {
		t.Fatal(err)
	}
	if len(primary.created) != 1 || primary.created[0] != "kb-user" {
		t.Fatalf("primary created = %v", primary.created)
	}
	if len(grouped.created) != 1 || grouped.created[0] != "kb-ictihat" {
		t.Fatalf("group created = %v", grouped.created)
	}

	result, err := routing.Search(context.Background(), &types.SearchRequest{KbIDs: []string{"kb-ictihat"}, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Chunks) != 1 || result.Chunks[0]["engine"] != "ictihat" {
		t.Fatalf("search = %+v", result.Chunks)
	}
}
