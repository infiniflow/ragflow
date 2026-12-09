package models

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
)

func (m *gnaniModel) transcribeBatch(ctx context.Context, endpoint string, c *APIConfig, model, language, filename string, audio []byte) (*ASRResponse, error) {
	jobs := endpoint + "/batch/jobs"
	config, err := json.Marshal(map[string]string{"model": model, "language_code": language})
	if err != nil {
		return nil, err
	}
	var job struct {
		ID     string `json:"job_id"`
		Status string
	}
	if err = m.gnaniUpload(ctx, jobs, c, "files", filename, audio, map[string]string{"config": string(config)}, &job); err != nil {
		return nil, err
	}
	id, err := uuid.Parse(job.ID)
	if err != nil {
		return nil, fmt.Errorf("invalid Prisma job ID: %w", err)
	}
	jobURL := jobs + "/" + id.String()
	request := func(method, path string, out any) error {
		req, err := http.NewRequestWithContext(ctx, method, jobURL+path, nil)
		if err != nil {
			return err
		}
		m.baseModel.applyAuth(req, c)
		return m.gnaniJSON(req, out)
	}
	if err = request(http.MethodPost, "/start", &job); err != nil {
		return nil, err
	}
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for job.Status != "COMPLETED" {
		switch job.Status {
		case "CREATED", "STARTING", "QUEUED", "IN_PROGRESS":
		default:
			return nil, fmt.Errorf("Prisma batch job %s ended with status %q", id, job.Status)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for Prisma batch job %s: %w", id, ctx.Err())
		case <-ticker.C:
		}
		if err = request(http.MethodGet, "", &job); err != nil {
			return nil, err
		}
	}
	var list struct {
		Data []struct {
			URL string `json:"transcript_url"`
		}
	}
	if err = request(http.MethodGet, "/files?status=COMPLETED", &list); err != nil {
		return nil, err
	}
	if len(list.Data) != 1 {
		return nil, fmt.Errorf("expected one completed file for Prisma batch job %s", id)
	}
	// The storage URL is presigned. Never forward the Gnani key.
	u, err := url.Parse(list.Data[0].URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("invalid Prisma transcript URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Text *string `json:"full_transcript"`
	}
	if err = m.gnaniJSON(req, &doc); err != nil {
		return nil, fmt.Errorf("could not download transcript for Prisma batch job %s", id)
	}
	if doc.Text == nil {
		return nil, fmt.Errorf("missing transcript for Prisma batch job %s", id)
	}
	return &ASRResponse{Text: *doc.Text}, nil
}
