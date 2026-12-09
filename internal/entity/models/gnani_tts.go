package models

import (
	"context"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"

	"ragflow/internal/common"
)

func gnaniSpeechBody(name, text *string, cfg *TTSConfig) (map[string]any, string, error) {
	if text == nil || *text == "" || utf8.RuneCountInString(*text) > 2048 {
		return nil, "", fmt.Errorf("Timbre requires 1–2048 characters")
	}
	if name == nil {
		return nil, "", fmt.Errorf("Timbre model is required")
	}
	var voice string
	switch *name {
	case "timbre-v3.0":
		voice = "Shivani"
	case "timbre-v2.5":
		voice = "Nalini"
	default:
		return nil, "", fmt.Errorf("unknown Timbre model %q", *name)
	}
	format := "mp3"
	body := map[string]any{"model": *name, "text": *text, "voice": voice, "language": "auto"}
	audio := map[string]any{}
	if cfg != nil {
		if cfg.Format != "" {
			format = cfg.Format
		}
		if lang, ok := cfg.Params["lang"]; ok {
			body["language"] = lang
		}
		for _, k := range []string{"voice", "language", "speed"} {
			if v, ok := cfg.Params[k]; ok {
				body[k] = v
			}
		}
		for _, k := range []string{"sample_rate", "bitrate"} {
			if v, ok := cfg.Params[k]; ok {
				audio[k] = v
			}
		}
	}
	mediaType := map[string]string{"mp3": "audio/mpeg", "wav": "audio/wav", "ogg": "audio/ogg", "raw": "application/octet-stream", "mulaw": "audio/basic", "alaw": "audio/alaw"}[format]
	if mediaType == "" {
		return nil, "", fmt.Errorf("unsupported Timbre audio format %q", format)
	}
	audio["container"] = format
	body["audio_config"] = audio
	return body, mediaType, nil
}

func (m *gnaniModel) AudioSpeech(ctx context.Context, name, text *string, c *APIConfig, cfg *TTSConfig, _ *common.ModelUsage) (*TTSResponse, error) {
	url, err := m.endpoint(c, m.baseModel.URLSuffix.TTS)
	if err != nil {
		return nil, err
	}
	body, mediaType, err := gnaniSpeechBody(name, text, cfg)
	if err != nil {
		return nil, err
	}
	data, err := m.baseModel.doRequest(ctx, url, c, body, nonStreamCallTimeout)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("Timbre returned no audio")
	}
	return &TTSResponse{Audio: data, MediaType: mediaType}, nil
}

func (m *gnaniModel) AudioSpeechWithSender(ctx context.Context, name, text *string, c *APIConfig, cfg *TTSConfig, _ *common.ModelUsage, send func(*string, *string) error) error {
	if send == nil {
		return fmt.Errorf("sender is required")
	}
	url, err := m.endpoint(c, "api/v1/tts/sse")
	if err != nil {
		return err
	}
	body, _, err := gnaniSpeechBody(name, text, cfg)
	if err != nil {
		return err
	}
	return m.baseModel.doStreamRequest(ctx, url, c, body, streamCallTimeout, func(r io.ReadCloser) error {
		type chunk struct {
			Audio []byte `json:"audio"`
			Final bool   `json:"is_final"`
			Error any    `json:"error"`
		}
		final := errors.New("Timbre stream complete")
		var received bool
		_, err := ParseSSEStream(r, func(event chunk) error {
			if event.Error != nil {
				return fmt.Errorf("Timbre synthesis failed: %v", event.Error)
			}
			if len(event.Audio) > 0 {
				received = true
				s := string(event.Audio)
				if err := send(&s, nil); err != nil {
					return err
				}
			}
			if event.Final {
				return final
			}
			return nil
		})
		if err != nil && err != final {
			return err
		}
		if err != final || !received {
			return fmt.Errorf("incomplete Timbre audio stream")
		}
		done := "[DONE]"
		return send(&done, nil)
	})
}
