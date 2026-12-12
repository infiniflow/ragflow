package models

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"ragflow/internal/common"
)

func (m *gnaniModel) TranscribeAudio(ctx context.Context, name, file *string, c *APIConfig, cfg *ASRConfig, _ *common.ModelUsage) (*ASRResponse, error) {
	endpoint, err := m.endpoint(c, m.baseModel.URLSuffix.ASR)
	if err != nil {
		return nil, err
	}
	if name == nil || (*name != "prisma-v3.0" && *name != "prisma-v2.5") {
		return nil, fmt.Errorf("expected a Prisma speech-to-text model")
	}
	if file == nil {
		return nil, fmt.Errorf("audio file is required")
	}
	language := "en-IN"
	if *name == "prisma-v3.0" {
		language = "indic-auto"
	}
	if cfg != nil {
		if v, ok := cfg.Params["language_code"]; ok {
			lang, ok := v.(string)
			if !ok || strings.TrimSpace(lang) == "" {
				return nil, fmt.Errorf("language_code must be a non-empty string")
			}
			language = lang
		}
	}
	audio, err := readPrismaAudio(*file)
	if err != nil {
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, nonStreamCallTimeout)
	defer cancel()
	fields := map[string]string{"language_code": language}
	// REST selects Prisma v2.5 by omission. Batch requires the model name.
	if *name == "prisma-v3.0" {
		fields["model"] = *name
	}
	var result struct {
		Transcript *string
		Truncated  bool
		Success    bool
		Error      struct{ Type string }
	}
	err = m.gnaniUpload(ctx, endpoint, c, "audio_file", filepath.Base(*file), audio, fields, &result)
	if err != nil {
		if e, ok := err.(*APIStatusError); ok && e.Status == http.StatusBadRequest && json.Unmarshal([]byte(e.Body), &result) == nil && result.Error.Type == "MAX_AUDIO_DURATION_EXCEEDED" {
			return m.transcribeBatch(ctx, endpoint, c, *name, language, filepath.Base(*file), audio)
		}
		return nil, err
	}
	if !result.Success || result.Transcript == nil {
		return nil, fmt.Errorf("Prisma returned no transcript")
	}
	if result.Truncated {
		return nil, fmt.Errorf("Prisma transcript was truncated; split the recording and retry")
	}
	return &ASRResponse{Text: *result.Transcript}, nil
}

func readPrismaAudio(file string) ([]byte, error) {
	// Chat uploads and ingestion both pass a local audio file. Only send regular audio files.
	info, err := os.Stat(file)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular audio file")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	// Keep the clip in a bounded multipart buffer. Batch accepts direct uploads up to 10 MiB.
	const maxAudio = 10 << 20
	if info.Size() > maxAudio {
		return nil, fmt.Errorf("Prisma direct uploads support files up to 10 MiB")
	}
	audio, err := io.ReadAll(io.LimitReader(f, maxAudio+1))
	if err != nil {
		return nil, err
	}
	if len(audio) > maxAudio {
		return nil, fmt.Errorf("audio file exceeds 10 MiB")
	}
	if !isPrismaAudio(audio) {
		return nil, fmt.Errorf("unsupported audio file; use WAV, MP3, OGG, FLAC, AAC or M4A")
	}
	return audio, nil
}

func isPrismaAudio(b []byte) bool {
	if len(b) < 12 {
		return false
	}
	switch {
	case string(b[:4]) == "RIFF":
		return string(b[8:12]) == "WAVE"
	case string(b[:4]) == "fLaC", string(b[:4]) == "OggS", string(b[:3]) == "ID3":
		return true
	case string(b[4:8]) == "ftyp": // M4A
		return true
	default: // MP3 or ADTS AAC frame sync
		return b[0] == 0xff && b[1]&0xe0 == 0xe0
	}
}

func (m *gnaniModel) gnaniUpload(ctx context.Context, url string, c *APIConfig, field, filename string, audio []byte, fields map[string]string, out any) error {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			return err
		}
	}
	part, err := w.CreateFormFile(field, filename)
	if err != nil {
		return err
	}
	if _, err = part.Write(audio); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	m.baseModel.applyAuth(req, c)
	return m.gnaniJSON(req, out)
}

func (m *gnaniModel) gnaniJSON(req *http.Request, out any) error {
	resp, err := m.baseModel.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, err := readModelErrorBody(resp.Body)
		if err != nil {
			return err
		}
		return &APIStatusError{Status: resp.StatusCode, Body: string(b)}
	}
	b, err := readModelResponseBody(resp.Body)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (m *gnaniModel) TranscribeAudioWithSender(ctx context.Context, name, file *string, c *APIConfig, cfg *ASRConfig, u *common.ModelUsage, send func(*string, *string) error) error {
	if send == nil {
		return fmt.Errorf("sender is required")
	}
	r, err := m.TranscribeAudio(ctx, name, file, c, cfg, u)
	if err != nil {
		return err
	}
	if err = send(&r.Text, nil); err != nil {
		return err
	}
	done := "[DONE]"
	return send(&done, nil)
}
