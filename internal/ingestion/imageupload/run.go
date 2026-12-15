package imageupload

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"

	"ragflow/internal/entity"
	"ragflow/internal/ingestion/chunkcache"
)

type runKey struct{}

type Run struct {
	Enabled         bool // Set after validating the effective pipeline configuration.
	deferSettlement bool
	Task            *entity.IngestionTask
	Cache           chunkcache.Store
	published       map[string]struct{}
}

func WithRun(ctx context.Context, run *Run) context.Context {
	return context.WithValue(ctx, runKey{}, run)
}

func FromContext(ctx context.Context) *Run {
	run, _ := ctx.Value(runKey{}).(*Run)
	return run
}

func journalKey(task *entity.IngestionTask) string {
	if task == nil || task.ID == "" || task.PipelineLogID == nil || *task.PipelineLogID == "" {
		return ""
	}
	return "chunk-image-refs:" + task.ID + ":" + *task.PipelineLogID
}

// Register records the intended write before the object store receives bytes.
func (r *Run) Register(ctx context.Context, chunkID string, index int, data []byte) (string, error) {
	journal := journalKey(r.Task)
	if journal == "" || r.Task.DocumentID == "" || r.Task.DatasetID == "" || r.Cache == nil {
		return "", errors.New("chunk image upload requires an ingestion run and journal")
	}
	// Keep the content identity stable. A separate suffix isolates concurrent
	// writers so that a cancelled run cannot reclaim a later upload.
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%d\x00", chunkID, index)
	h.Write(data)
	run := sha256.Sum256([]byte(journal))
	key := fmt.Sprintf("chunk-image-%x.%x", h.Sum(nil), run[:16])
	entry, err := json.Marshal(entity.ImageRefOwner{ChunkID: chunkID, ImageID: r.Task.DatasetID + "-" + key})
	if err != nil {
		return "", err
	}
	if !r.Cache.SAdd(ctx, journal, string(entry)) {
		return "", errors.New("could not register chunk image upload")
	}
	return key, nil
}

// MarkPublished protects acknowledged rows even before the engine's search refresh.
func (r *Run) MarkPublished(rows []map[string]any) {
	if r == nil {
		return
	}
	r.published = make(map[string]struct{})
	for _, row := range rows {
		for _, ref := range entity.StoredChunkImageRefs(row) {
			r.published[ref.ImageID] = struct{}{}
		}
	}
}

// DeferSettlement keeps the journal when indexing ended with unknown visibility.
func (r *Run) DeferSettlement() {
	if r != nil {
		r.deferSettlement = true
	}
}

// Settle passes unpublished uploads to reclaim and clears the journal only
// after successful cleanup. Failed cleanup can be retried on a later run.
func (r *Run) Settle(ctx context.Context, reclaim func([]entity.ImageRefOwner) error) error {
	journal := journalKey(r.Task)
	if r.deferSettlement || journal == "" || r.Cache == nil {
		return nil
	}
	raw, err := r.Cache.SMembers(ctx, journal)
	if err != nil || len(raw) == 0 {
		return err
	}
	entries := make([]entity.ImageRefOwner, 0, len(raw))
	for _, value := range raw {
		var entry entity.ImageRefOwner
		if err := json.Unmarshal([]byte(value), &entry); err != nil {
			return fmt.Errorf("decode pending chunk image: %w", err)
		}
		if _, ok := r.published[entry.ImageID]; !ok {
			entries = append(entries, entry)
		}
	}
	if len(entries) > 0 {
		if err := reclaim(entries); err != nil {
			return err
		}
	}
	if !r.Cache.Delete(ctx, journal) {
		return errors.New("could not clear chunk image upload journal")
	}
	return nil
}
