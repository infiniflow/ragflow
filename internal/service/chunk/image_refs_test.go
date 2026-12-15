package chunk

import (
	"reflect"
	"testing"

	"ragflow/internal/entity"
)

func TestReanchorChunkImagesUsesUniqueUnicodeLines(t *testing.T) {
	existing := map[string]any{"content_with_weight": "前😊\n图 1\n段落\n图 2", "extra": `{"producer":"PDF"}`}
	entity.SetChunkImageRefs(existing, []entity.ChunkImageRef{
		{ImageID: "first", TextOffset: 3}, {ImageID: "second", TextOffset: 10},
	})
	updated := map[string]any{"content_with_weight": "新增\n前😊\n图 1\n图 2\n图 2"}
	reanchorChunkImages(existing, updated)
	got := entity.StoredChunkImageRefs(updated)
	want := []entity.ChunkImageRef{
		{ImageID: "first", TextOffset: 6}, {ImageID: "second", TextOffset: 17},
	}
	if !reflect.DeepEqual(got, want) || updated["extra"].(map[string]any)["producer"] != "PDF" {
		t.Fatalf("updated refs = %#v, extra = %#v", got, updated["extra"])
	}
}
